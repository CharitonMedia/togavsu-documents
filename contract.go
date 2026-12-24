package documents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// documents.generate.v1 (docs/contracts/documents.generate.v1.md): another module, such
// as Workflows, generates a document from one of the firm's templates. The core forwards
// the consumer's call here, signed with this module's webhook secret and naming the
// consumer, with the context token of the person the document is made for. Every answer
// is HTTP 200 with {"ok": true, "result"} or {"ok": false, "error"}; only a bad
// signature is 401.
//
// The generator is the one the Documents screen uses (generate). The values a caller
// sends are used for the one run and never stored or logged (MOD-DOC-16).

// genContract is the contract the module provides.
const genContract = "documents.generate.v1"

// The headers the core sets on a forwarded contract call.
const (
	contractHeader         = "X-Togavsu-Contract"
	contractConsumerHeader = "X-Togavsu-Contract-Consumer"
)

// coreSender is the sender id of a delivery the core itself makes, such as an event. A
// contract call always names the consuming module.
const coreSender = "core"

// The contract's refusal codes.
const (
	codeMissingInput     = "missing_input"
	codeTemplateArchived = "template_archived"
	codeNotFound         = "not_found"
	codeNotAllowed       = "not_allowed"
	codeInvalidInput     = "invalid_input"
	codeUnsupported      = "unsupported"
	codeUnavailable      = "unavailable"
)

// The words staff read with a refusal.
const (
	msgNotAllowed    = "Sign in as a firm user to generate documents."
	msgOtherMatter   = "This screen is for another matter."
	msgUnavailable   = "Documents can't do this right now. Try again."
	msgStillRunning  = "This document is still being made. Try again shortly."
	msgChooseClient  = "Choose which client this document is for."
	msgRepeatingList = "This template asks for a repeating list. Generate it from Documents."
	msgGone          = "The document made for this request is no longer on the matter."
)

// inputClient is the inputs key that picks the client, and its label.
const (
	inputClient      = "client_contact_id"
	inputClientLabel = "Client"
)

var (
	// second is one second, in nanoseconds.
	second = time.Duration(1000 * 1000 * 1000)
	// contractClaimStaleSeconds: a request with no run after ten minutes was dropped by a
	// call that never finished, and the next call takes it over (contract, Repeats).
	contractClaimStaleSeconds = int64(ten * ten * (three + three))
	// contractRunLimit: a run for a contract call gets five minutes, however long the
	// caller waits (contract, Repeats).
	contractRunLimit = time.Duration(five*ten*(three+three)) * second
	// contractTidyLimit: releasing a refused request's row gets ten seconds.
	contractTidyLimit = time.Duration(ten) * second
)

// requestUUID is the form a request_id must have.
var requestUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type contractAnswer struct {
	OK     bool           `json:"ok"`
	Result any            `json:"result,omitempty"`
	Error  *contractError `json:"error,omitempty"`
}

type contractError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Missing is sent only with missing_input: every value the next call must carry.
	Missing []contractMissing `json:"missing,omitempty"`
}

// contractMissing is one value a caller sends in inputs.
type contractMissing struct {
	Token    string           `json:"token"`
	Label    string           `json:"label"`
	Type     string           `json:"type"`
	Required bool             `json:"required"`
	Choices  []contractChoice `json:"choices"`
}

type contractChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type contractTemplate struct {
	TemplateID      string   `json:"template_id"`
	Name            string   `json:"name"`
	Kind            string   `json:"kind"`
	PracticeAreaIDs []string `json:"practice_area_ids"`
}

type contractFile struct {
	FileID      string `json:"file_id"`
	TemplateID  string `json:"template_id"`
	ArrivalName string `json:"arrival_name"`
}

type contractGenerated struct {
	RunID string         `json:"run_id"`
	Files []contractFile `json:"files"`
}

func refused(code, msg string) contractAnswer {
	return contractAnswer{Error: &contractError{Code: code, Message: msg}}
}

// sentence starts a refusal the generator worded in lower case with a capital.
func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// contract serves POST /contracts/documents.generate.v1/{op}.
func (s *Server) contract(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	skew := s.c.SkewSeconds
	if skew < one {
		skew = webhookSkewSeconds
	}
	// The sender first: the signature binds the consuming module, so one module can't
	// call as another and a core event can't be replayed as a contract call.
	sender, err := modulekit.VerifyWebhookSender(s.c.WebhookSecret, r.Header, body, s.c.Now(), time.Duration(skew)*second)
	if err != nil || sender == coreSender || sender != r.Header.Get(contractConsumerHeader) || r.Header.Get(contractHeader) != genContract {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "bad_signature", "message": "the contract call signature does not verify"})
		return
	}
	writeJSON(w, http.StatusOK, s.contractCall(r, sender, r.PathValue("op"), body))
}

// contractCall checks the person and runs the operation.
func (s *Server) contractCall(r *http.Request, consumer, op string, body []byte) contractAnswer {
	ctx := r.Context()
	v, err := s.viewer(r)
	switch {
	case errors.Is(err, errNoViewer):
		return refused(codeNotAllowed, msgNotAllowed)
	case err != nil:
		s.c.Log.Printf("documents: contract %s from %s: %v", op, consumer, err)
		return refused(codeUnavailable, msgUnavailable)
	case !v.firm():
		return refused(codeNotAllowed, msgNotAllowed)
	}
	var env struct {
		RequestID string          `json:"request_id"`
		Input     json.RawMessage `json:"input"`
	}
	if json.Unmarshal(body, &env) != nil {
		return refused(codeInvalidInput, "Send request_id and input as JSON.")
	}
	switch op {
	case "list_templates":
		return s.contractTemplates(ctx, consumer)
	case "generate":
		return s.contractGenerate(ctx, v, consumer, strings.TrimSpace(env.RequestID), env.Input)
	}
	return refused(codeUnsupported, genContract+" has no operation "+op+".")
}

// contractTemplates lists the active templates by name.
func (s *Server) contractTemplates(ctx context.Context, consumer string) contractAnswer {
	ts, err := s.templates(ctx, statusActive)
	if err != nil {
		s.c.Log.Printf("documents: contract list_templates from %s: %v", consumer, err)
		return refused(codeUnavailable, msgUnavailable)
	}
	out := []contractTemplate{}
	for _, t := range ts {
		out = append(out, contractTemplate{TemplateID: t.ID, Name: t.Name, Kind: "template", PracticeAreaIDs: nonNil(t.PracticeAreaIDs)})
	}
	return contractAnswer{OK: true, Result: map[string]any{"templates": out}}
}

// contractGenerate makes one document for a consumer's request, once.
func (s *Server) contractGenerate(ctx context.Context, v viewer, consumer, requestID string, raw json.RawMessage) contractAnswer {
	var in struct {
		TemplateID string            `json:"template_id"`
		MatterID   string            `json:"matter_id"`
		Inputs     map[string]string `json:"inputs"`
	}
	if len(raw) == zero || json.Unmarshal(raw, &in) != nil {
		return refused(codeInvalidInput, "The input isn't readable. Send template_id, matter_id and inputs, with every value in inputs as text.")
	}
	in.TemplateID, in.MatterID = strings.TrimSpace(in.TemplateID), strings.TrimSpace(in.MatterID)
	switch {
	case !requestUUID.MatchString(requestID):
		return refused(codeInvalidInput, "Send a UUID as request_id.")
	case in.TemplateID == "" || in.MatterID == "":
		return refused(codeInvalidInput, "Send a template_id and a matter_id.")
	case v.MatterID != "" && v.MatterID != in.MatterID:
		return refused(codeNotAllowed, msgOtherMatter)
	}
	// The matter as the person, before anything else, repeats included: a repeat never
	// tells someone about a matter they can't open.
	if _, err := s.getMatter(ctx, v.Token, in.MatterID); err != nil {
		if status, _ := statusOf(err); status == http.StatusUnprocessableEntity {
			return refused(codeInvalidInput, "Send a matter's id as matter_id.")
		}
		return s.contractRefusal(consumer, err, "That matter wasn't found, or you can't open it.")
	}
	gi := generateInput{TemplateID: in.TemplateID, MatterID: in.MatterID, Values: map[string]string{}}
	gi.answers.json = map[string]any{}
	for key, val := range in.Inputs {
		switch q, isAnswer := strings.CutPrefix(key, answerPrefix); {
		case key == inputClient:
			gi.ClientContactID = strings.TrimSpace(val)
		case isAnswer:
			gi.answers.json[q] = val
			// A template may read answers.<name> with no question of that name. The
			// generator then asks for it as a token, under its full name.
			gi.Values[key] = val
		default:
			gi.Values[key] = val
		}
	}

	runID, held := s.contractClaim(ctx, v, consumer, requestID, in.MatterID, in.TemplateID)
	if held != nil {
		return *held
	}
	gi.runID = runID
	// The caller hanging up doesn't stop a run halfway.
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), contractRunLimit)
	defer cancel()
	run, err := s.generate(bg, v, in.MatterID, gi)
	if err == nil {
		if len(run.FileIDs) == zero {
			return refused(codeUnavailable, msgUnavailable)
		}
		return contractAnswer{OK: true, Result: contractGenerated{RunID: run.ID, Files: []contractFile{
			{FileID: run.FileIDs[zero], TemplateID: in.TemplateID, ArrivalName: run.arrivalNames[zero]}}}}
	}
	// Nothing was published unless the run got as far as "succeeded": the request's row
	// goes, so the same request_id can be sent again. Once the core has published the
	// file the row stays, whatever failed after, so a repeat can't make a second one
	// straight away.
	if run == nil || run.Outcome != "succeeded" {
		s.contractRelease(ctx, consumer, requestID, runID)
	}
	status, body := statusOf(err)
	var ie *inputError
	if status == http.StatusUnprocessableEntity && !(errors.As(err, &ie) && ie.Code == "generation_failed") {
		return s.contractMissing(bg, v, consumer, gi, body)
	}
	return s.contractRefusal(consumer, err, "That template wasn't found.")
}

// contractClaim takes the request for a new run and returns the run's id, or the answer
// to give instead: the first result for a repeat, or a refusal.
func (s *Server) contractClaim(ctx context.Context, v viewer, consumer, requestID, matterID, templateID string) (string, *contractAnswer) {
	fail := func(err error) (string, *contractAnswer) {
		s.c.Log.Printf("documents: contract request %s from %s: %v", requestID, consumer, err)
		a := refused(codeUnavailable, msgUnavailable)
		return "", &a
	}
	runID, now := s.id(), s.now()
	res, err := s.c.DB.ExecContext(ctx, `INSERT INTO contract_requests (consumer, request_id, run_id, matter_id, template_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, consumer, requestID, runID, matterID, templateID, now)
	if err != nil {
		return fail(err)
	}
	if n, _ := res.RowsAffected(); n == int64(one) {
		return runID, nil
	}
	var heldRun, heldMatter, heldTemplate string
	var at int64
	err = s.c.DB.QueryRowContext(ctx, `SELECT run_id, matter_id, template_id, created_at FROM contract_requests WHERE consumer = $1 AND request_id = $2`,
		consumer, requestID).Scan(&heldRun, &heldMatter, &heldTemplate, &at)
	if errors.Is(err, sql.ErrNoRows) {
		// The first call was refused and released the row between the two statements.
		a := refused(codeUnavailable, msgStillRunning)
		return "", &a
	}
	if err != nil {
		return fail(err)
	}
	if heldMatter != matterID || heldTemplate != templateID {
		a := refused(codeInvalidInput, "This request_id was already used for another document.")
		return "", &a
	}
	var outcome string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT outcome FROM generation_runs WHERE id = $1`, heldRun).Scan(&outcome); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fail(err)
	}
	switch {
	case outcome == "succeeded" || outcome == "pdf_failed":
		a := s.contractReplay(ctx, v, consumer, heldRun)
		return "", &a
	case outcome == "failed" || (outcome == "" && at < now-contractClaimStaleSeconds):
		// One conditional update on the row as it was read, so only one caller wins.
		res, err := s.c.DB.ExecContext(ctx, `UPDATE contract_requests SET run_id = $3, created_at = $4
WHERE consumer = $1 AND request_id = $2 AND run_id = $5 AND created_at = $6`, consumer, requestID, runID, now, heldRun, at)
		if err != nil {
			return fail(err)
		}
		if n, _ := res.RowsAffected(); n == int64(one) {
			return runID, nil
		}
	}
	a := refused(codeUnavailable, msgStillRunning)
	return "", &a
}

// contractRelease drops the row of a request that made nothing. It runs after the
// caller may have gone, and only while the row is still this call's.
func (s *Server) contractRelease(ctx context.Context, consumer, requestID, runID string) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), contractTidyLimit)
	defer cancel()
	if _, err := s.c.DB.ExecContext(bg, `DELETE FROM contract_requests WHERE consumer = $1 AND request_id = $2 AND run_id = $3`, consumer, requestID, runID); err != nil {
		s.c.Log.Printf("documents: contract request %s from %s: release: %v", requestID, consumer, err)
	}
}

// contractReplay answers a repeat with the document its request already made. The file's
// name is read from the core now, as the person, because it may have been renamed.
func (s *Server) contractReplay(ctx context.Context, v viewer, consumer, runID string) contractAnswer {
	var fileID, templateID string
	err := s.c.DB.QueryRowContext(ctx, `SELECT file_id, template_id FROM generated_files WHERE run_id = $1 ORDER BY file_id LIMIT 1`, runID).Scan(&fileID, &templateID)
	if errors.Is(err, sql.ErrNoRows) {
		return refused(codeNotFound, msgGone)
	}
	if err != nil {
		s.c.Log.Printf("documents: contract run %s for %s: %v", runID, consumer, err)
		return refused(codeUnavailable, msgUnavailable)
	}
	f, err := s.getFile(ctx, v.Token, fileID)
	if err != nil {
		return s.contractRefusal(consumer, err, msgGone)
	}
	return contractAnswer{OK: true, Result: contractGenerated{RunID: runID, Files: []contractFile{
		{FileID: fileID, TemplateID: templateID, ArrivalName: fileName(f)}}}}
}

// contractRefusal turns an error of the module or the core into the contract's codes.
// gone is what a 404 means where it happened.
func (s *Server) contractRefusal(consumer string, err error, gone string) contractAnswer {
	status, _ := statusOf(err)
	var ie *inputError
	mine := errors.As(err, &ie)
	switch {
	case status == http.StatusNotFound:
		return refused(codeNotFound, gone)
	case mine && ie.Code == "conflict":
		return refused(codeTemplateArchived, sentence(ie.Msg)+".")
	case mine && ie.Code == "generation_failed" && (status == http.StatusConflict || status == http.StatusUnprocessableEntity):
		return refused(codeInvalidInput, ie.Msg)
	case errors.Is(err, errNoViewer):
		return refused(codeNotAllowed, msgNotAllowed)
	}
	s.c.Log.Printf("documents: contract call from %s: %v", consumer, err)
	return refused(codeUnavailable, msgUnavailable)
}

// contractMissing answers a run the generator refused for its values: every value the
// caller must send next time, in the order the Documents screen asks for them. body is
// the generator's refusal, which names templates and tokens and never a value.
func (s *Server) contractMissing(ctx context.Context, v viewer, consumer string, in generateInput, body map[string]any) contractAnswer {
	msg, _ := body["message"].(string)
	if code, _ := body["code"].(string); code == "client_choice_required" {
		msg = msgChooseClient
	}
	a, _, _, err := s.assembly(ctx, v, in.MatterID, in, true)
	if err != nil && !errors.Is(err, errChooseClient) {
		if status, b := statusOf(err); status == http.StatusUnprocessableEntity {
			m, _ := b["message"].(string)
			return refused(codeInvalidInput, sentence(m))
		}
		return s.contractRefusal(consumer, err, "That template wasn't found.")
	}
	if a == nil {
		return refused(codeInvalidInput, sentence(msg))
	}
	missing := []contractMissing{}
	if a.NeedsClientChoice {
		m := contractMissing{Token: inputClient, Label: inputClientLabel, Type: qChoice, Required: true, Choices: []contractChoice{}}
		for _, c := range a.Clients {
			m.Choices = append(m.Choices, contractChoice{Value: c.ContactID, Label: c.Name})
		}
		missing = append(missing, m)
	}
	for _, row := range a.Tokens {
		if row.NeedsInput {
			missing = append(missing, contractMissing{Token: row.Name, Label: row.Name, Type: qText, Required: true, Choices: []contractChoice{}})
		}
	}
	needsList := false
	for _, q := range a.Questions {
		if q.Type == qGroup {
			needsList = needsList || q.Required
			continue
		}
		m := contractMissing{Token: answerPrefix + q.Name, Label: q.Label, Type: q.Type, Required: q.Required && q.When == nil, Choices: []contractChoice{}}
		if q.Type == qChoice {
			for _, o := range q.Options {
				m.Choices = append(m.Choices, contractChoice{Value: o, Label: o})
			}
		}
		missing = append(missing, m)
	}
	switch {
	case len(a.Refused) > zero:
		// The template itself is broken: no value fixes it.
		return refused(codeInvalidInput, sentence(msg))
	case needsList:
		return refused(codeUnsupported, msgRepeatingList)
	case len(missing) > zero:
		return contractAnswer{Error: &contractError{Code: codeMissingInput, Message: sentence(msg), Missing: missing}}
	}
	return refused(codeInvalidInput, sentence(msg))
}

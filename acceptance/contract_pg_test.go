package acceptance

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	documents "github.com/CharitonMedia/togavsu-documents"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// documents.generate.v1 on the real core (docs/SPEC.md section 7.12). A small signed
// module that consumes the contract is installed and linked to Documents, and every call
// goes through the core's own contract route, so the signature, the consumer binding and
// the forwarded context token are the ones a real consumer such as Workflows gets.

const (
	genContract = "documents.generate.v1"
	consumerID  = "docs-generate-consumer"
)

// consumerFiles is the package of the consuming test module.
func consumerFiles() map[string][]byte {
	manifest := `id: ` + consumerID + `
name: Documents Generate Consumer
version: "1.0.0"
author: Chariton Media
homepage: https://github.com/CharitonMedia/togavsu-documents
license: Same as Togavsu
price: Free
container:
  image: ghcr.io/charitonmedia/togavsu-docs-generate-consumer
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  port: 8080
  events: /events
permissions:
  - scope: contracts:call
    reason: Call documents.generate.v1 in the Documents acceptance tests.
consumes:
  - contract: ` + genContract + `
help:
  heading: Documents Generate Consumer
  pages:
    - id: overview
      title: Documents Generate Consumer
      keywords: [documents, generate, consumer]
      covers: []
      body: |
        Acceptance-only consumer of documents.generate.v1.
`
	return map[string][]byte{
		modulekit.ManifestFile:         []byte(manifest),
		"migrations/0001_consumer.sql": []byte("-- Acceptance consumer schema.\nCREATE TABLE consumer_marker (id TEXT PRIMARY KEY);\n"),
	}
}

// consumer installs the consuming test module and approves its one permission.
func (k *kit) consumer() {
	k.t.Helper()
	k.Handle(consumerID, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	signed, _, err := modulekit.BuildInstallable(priv, consumerFiles())
	if err != nil {
		k.t.Fatal(err)
	}
	k.TrustKey("Documents consumer test key", pub)
	k.Install(signed)
	k.ApproveAll(consumerID)
}

// link asks the core, as the admin, to link the consumer to Documents.
func (k *kit) link() coretest.Resp {
	k.t.Helper()
	return k.Admin.Do("POST", "/api/v1/modules/contract-links", map[string]any{"contract": genContract, "consumer_id": consumerID, "provider_id": documents.ID})
}

// linked is installed with the consumer installed and linked to Documents.
func linked(t *testing.T) *kit {
	t.Helper()
	k := installed(t)
	k.consumer()
	k.want(k.link(), http.StatusCreated)
	return k
}

// answer is a contract answer.
type answer struct {
	OK     bool `json:"ok"`
	Result struct {
		RunID string `json:"run_id"`
		Files []struct {
			FileID      string `json:"file_id"`
			TemplateID  string `json:"template_id"`
			ArrivalName string `json:"arrival_name"`
		} `json:"files"`
		Templates []struct {
			TemplateID      string   `json:"template_id"`
			Name            string   `json:"name"`
			Kind            string   `json:"kind"`
			PracticeAreaIDs []string `json:"practice_area_ids"`
		} `json:"templates"`
	} `json:"result"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Missing []struct {
			Token    string `json:"token"`
			Label    string `json:"label"`
			Type     string `json:"type"`
			Required bool   `json:"required"`
			Choices  []struct {
				Value string `json:"value"`
				Label string `json:"label"`
			} `json:"choices"`
		} `json:"missing"`
	} `json:"error"`
	// raw is the answer as it was sent.
	raw string
}

// missing finds one value of a missing_input answer by its token.
func (a answer) missing(token string) (int, bool) {
	for i, m := range a.Error.Missing {
		if m.Token == token {
			return i, true
		}
	}
	return 0, false
}

// callTok calls an operation through the core as the consumer, with the context token
// tok ("" for a call with no person).
func (k *kit) callTok(tok, op string, body map[string]any) coretest.Resp {
	cl := k.ModuleClient(consumerID)
	path := "/api/v1/modules/contracts/" + genContract + "/" + op
	if tok == "" {
		return cl.Do("POST", path, body)
	}
	return cl.Do("POST", path, body, coretest.ContextHeader, tok)
}

// call calls an operation for who (on matter's screen when matter is set) and reads the
// answer. Every contract answer is HTTP 200.
func (k *kit) call(who, matter, op string, body map[string]any) answer {
	k.t.Helper()
	tok := ""
	if who != "" {
		tok = k.ContextFor(who, consumerID, matter)
	}
	return k.read(k.callTok(tok, op, body))
}

func (k *kit) read(r coretest.Resp) answer {
	k.t.Helper()
	var a answer
	k.decode(k.want(r, http.StatusOK), &a)
	a.raw = r.Body
	return a
}

// request is a generate request.
func request(id, template, matter string, inputs map[string]string) map[string]any {
	if inputs == nil {
		inputs = map[string]string{}
	}
	return map[string]any{"request_id": id, "input": map[string]any{"template_id": template, "matter_id": matter, "inputs": inputs, "on_behalf_of_user_id": nil}}
}

// refusal fails the test unless a refuses with code.
func (k *kit) refusal(a answer, code string) answer {
	k.t.Helper()
	if a.OK || a.Error.Code != code {
		k.t.Fatalf("want the refusal %s: %s", code, a.raw)
	}
	if code != "missing_input" && strings.Contains(a.raw, `"missing"`) {
		k.t.Fatalf("missing is sent only with missing_input: %s", a.raw)
	}
	return a
}

// made fails the test unless a is one generated DOCX of template, and returns its run
// and file ids.
func (k *kit) made(a answer, template string) (string, string) {
	k.t.Helper()
	if !a.OK || a.Result.RunID == "" || len(a.Result.Files) != 1 || a.Result.Files[0].FileID == "" || a.Result.Files[0].TemplateID != template ||
		!strings.HasSuffix(a.Result.Files[0].ArrivalName, ".docx") {
		k.t.Fatalf("want one generated DOCX: %s", a.raw)
	}
	return a.Result.RunID, a.Result.Files[0].FileID
}

// MOD-DOC-40: the core links a consumer to Documents once contracts:provide is approved
// and refuses before; an unsigned call, a call signed as the core, and a call whose
// consumer header doesn't match the signature each get 401.
func TestMODDOC40ContractLinkAndSender(t *testing.T) {
	t.Run("refused without contracts:provide", func(t *testing.T) {
		k := newKit(t)
		k.Install(k.signed)
		k.want(k.decide("contracts:provide"), http.StatusOK)
		k.consumer()
		r := k.link()
		// The core names the provider and its missing permission in plain words.
		var refused struct{ Code, Field, Message string }
		k.decode(r, &refused)
		if r.Code != http.StatusBadRequest || refused.Code != "validation" || refused.Field != "provider_id" ||
			!strings.Contains(refused.Message, "needs its permission to provide services approved first") {
			t.Fatalf("link without contracts:provide: %d %s", r.Code, r.Body)
		}
		// Nothing else in Documents changes without the permission.
		k.want(k.do(coretest.Staff, "GET", "/templates", "", nil), http.StatusOK)
		// The call itself is refused by the core, which never reaches Documents.
		if r := k.callTok(k.ContextFor(coretest.Staff, consumerID, ""), "list_templates", map[string]any{"request_id": "00000000-0000-4000-8000-000000000001", "input": map[string]any{}}); r.Code == http.StatusOK {
			t.Fatalf("an unlinked call was answered: %s", r.Body)
		}
	})

	k := linked(t)
	s := k.served.Load()
	if s == nil {
		t.Fatal("the module was never deployed")
	}
	body := []byte(`{"request_id":"00000000-0000-4000-8000-000000000002","input":{}}`)
	send := func(hdr http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/contracts/"+genContract+"/list_templates", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for name, vs := range hdr {
			req.Header[name] = vs
		}
		rec := httptest.NewRecorder()
		s.handler.ServeHTTP(rec, req)
		return rec
	}
	with := func(h http.Header, contract, consumer string) http.Header {
		h = h.Clone()
		h.Set("X-Togavsu-Contract", contract)
		h.Set("X-Togavsu-Contract-Consumer", consumer)
		return h
	}
	now := time.Now()
	asConsumer := modulekit.SignWebhookSenderHeaders(s.secret, now, consumerID, body)
	if asConsumer == nil {
		t.Fatal("no sender signature for the consumer")
	}
	for name, hdr := range map[string]http.Header{
		"unsigned":                     with(http.Header{}, genContract, consumerID),
		"signed as the core":           with(modulekit.SignCoreWebhookHeaders(s.secret, now, body), genContract, "core"),
		"another consumer in a header": with(asConsumer, genContract, "another-module"),
		"another contract":             with(asConsumer, "other.generate.v1", consumerID),
		"signed with another secret":   with(modulekit.SignWebhookSenderHeaders("not-the-secret", now, consumerID, body), genContract, consumerID),
	} {
		if rec := send(hdr); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// The same call, signed as the core signs it, passes the sender check: it is answered
	// 200, and refused only for carrying no person.
	rec := send(with(asConsumer, genContract, consumerID))
	var a answer
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &a) != nil || a.OK || a.Error.Code != "not_allowed" {
		t.Fatalf("a well signed call with no person: %d %s", rec.Code, rec.Body.String())
	}
}

// MOD-DOC-41: a staff user and an attorney each generate a document, a draft on the
// matter with one documents.generated event, authored by that person; a call with no
// person, and one from a client, are not_allowed and make no run and no file.
func TestMODDOC41ContractGenerate(t *testing.T) {
	k := linked(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Entry of appearance", docx(para("Entry of appearance for {{client_full_name}}")), nil)
	files := k.Count(`SELECT count(*) FROM core.files`)

	k.refusal(k.call("", "", "generate", request("10000000-0000-4000-8000-000000000001", tm.ID, w.Matter, nil)), "not_allowed")
	k.refusal(k.call(coretest.ClientRole, "", "generate", request("10000000-0000-4000-8000-000000000002", tm.ID, w.Matter, nil)), "not_allowed")
	k.refusal(k.call(coretest.Accountant, "", "generate", request("10000000-0000-4000-8000-000000000003", tm.ID, w.Matter, nil)), "not_allowed")
	k.refusal(k.call(coretest.ClientRole, "", "list_templates", map[string]any{"request_id": "10000000-0000-4000-8000-000000000004", "input": map[string]any{}}), "not_allowed")
	// A token for one matter's screen doesn't generate on another matter.
	k.refusal(k.call(coretest.Staff, k.Open, "generate", request("10000000-0000-4000-8000-000000000005", tm.ID, w.Matter, nil)), "not_allowed")
	if k.Count(`SELECT count(*) FROM core.files`) != files || k.moduleCount(`SELECT count(*) FROM generation_runs`) != 0 ||
		k.moduleCount(`SELECT count(*) FROM contract_requests`) != 0 {
		t.Fatal("a refused call made a file, a run or a request row")
	}

	seen := map[string]bool{}
	for i, who := range []string{coretest.Staff, coretest.Attorney} {
		id := "10000000-0000-4000-8000-00000000001" + string(rune('0'+i))
		// The second person calls from the matter's own screen.
		screen := ""
		if i > 0 {
			screen = w.Matter
		}
		a := k.call(who, screen, "generate", request(id, tm.ID, w.Matter, nil))
		runID, fileID := k.made(a, tm.ID)
		if seen[fileID] {
			t.Fatalf("%s got the other person's file", who)
		}
		seen[fileID] = true
		if name := a.Result.Files[0].ArrivalName; !strings.HasPrefix(name, "entry-of-appearance-") {
			t.Errorf("arrival name %q", name)
		}
		if got := k.text(fileID); got != "Entry of appearance for Avery Sample" {
			t.Errorf("%s: text %q", who, got)
		}
		var f struct {
			MatterID         *string `json:"matter_id"`
			Status           *string `json:"status"`
			SharedWithClient bool    `json:"shared_with_client"`
			Source           string  `json:"source"`
		}
		k.want(k.coreJSON(who, "/api/v1/files/"+fileID, &f), http.StatusOK)
		if f.MatterID == nil || *f.MatterID != w.Matter || f.Status == nil || *f.Status != "draft" || f.SharedWithClient || f.Source != documents.ID {
			t.Errorf("%s: draft %+v", who, f)
		}
		user := k.As(who).ID
		if k.Count(`SELECT count(*) FROM core.files WHERE id = $1 AND created_by = $2`, fileID, user) != 1 {
			t.Errorf("the file isn't authored by the %s", who)
		}
		if k.moduleCount(`SELECT count(*) FROM generation_runs WHERE id = $1 AND actor_user_id = $2 AND outcome = 'succeeded' AND matter_id = $3`, runID, user, w.Matter) != 1 {
			t.Errorf("the run isn't the %s's", who)
		}
		if n := k.Count(`SELECT count(*) FROM core.events WHERE action = 'documents.generated' AND matter_id = $1 AND (created_by = $2 OR actor_id = $2)`, w.Matter, user); n != 1 {
			t.Errorf("%d documents.generated events by the %s, want 1", n, who)
		}
	}
	if n := k.Count(`SELECT count(*) FROM core.events WHERE action = 'documents.generated' AND matter_id = $1`, w.Matter); n != 2 {
		t.Fatalf("%d documents.generated events, want 2", n)
	}
	if k.Count(`SELECT count(*) FROM core.files`) != files+2 {
		t.Fatal("two runs didn't make two files")
	}
}

// MOD-DOC-42 and 45: a matter the person can't open and an unknown template are
// not_found; an archived template is template_archived and list_templates leaves it out;
// a required repeating group is unsupported; a request that isn't well formed is
// invalid_input.
func TestMODDOC42ContractRefusals(t *testing.T) {
	k := linked(t)
	k.needsGeneration()
	w := k.world()
	letter := k.template(coretest.Attorney, "Letter", docx(para("Dear {{client_full_name}},")), nil)
	old := k.template(coretest.Attorney, "Archived letter", docx(para("Dear {{client_full_name}},")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+old.ID+"/archive", "", nil), http.StatusOK)
	list := k.template(coretest.Attorney, "Children notice", docx(para("{% for child in answers.children %}")+para("{{ child.name }}")+para("{% endfor %}")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+list.ID+"/questions", "", map[string]any{"questions": []map[string]any{
		{"name": "children", "type": "group", "label": "Children", "required": true, "fields": []map[string]any{
			{"name": "name", "type": "text", "label": "Child's full name", "required": true}}},
	}}), http.StatusOK)
	files := k.Count(`SELECT count(*) FROM core.files`)

	// The core answers a matter that doesn't exist and one the person can't open alike.
	const noMatter = "0195d5a0-0000-7000-8000-00000000dead"
	k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000001", letter.ID, noMatter, nil)), "not_found")
	k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000002", "no-such-template", w.Matter, nil)), "not_found")
	if a := k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000003", old.ID, w.Matter, nil)), "template_archived"); !strings.Contains(a.Error.Message, "Archived letter") {
		t.Errorf("the refusal doesn't name the template: %s", a.raw)
	}
	if a := k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000004", list.ID, w.Matter, nil)), "unsupported"); !strings.Contains(a.Error.Message, "repeating list") {
		t.Errorf("unsupported: %s", a.raw)
	}
	k.refusal(k.call(coretest.Staff, "", "generate", request("not-a-uuid", letter.ID, w.Matter, nil)), "invalid_input")
	k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000005", "", w.Matter, nil)), "invalid_input")
	k.refusal(k.call(coretest.Staff, "", "generate", request("20000000-0000-4000-8000-000000000006", letter.ID, "", nil)), "invalid_input")
	k.refusal(k.call(coretest.Staff, "", "generate", map[string]any{"request_id": "20000000-0000-4000-8000-000000000007",
		"input": map[string]any{"template_id": letter.ID, "matter_id": w.Matter, "inputs": map[string]any{"count": 3}}}), "invalid_input")
	if k.Count(`SELECT count(*) FROM core.files`) != files || k.moduleCount(`SELECT count(*) FROM contract_requests`) != 0 {
		t.Fatal("a refused call made a file or left a request row")
	}

	a := k.call(coretest.Staff, "", "list_templates", map[string]any{"request_id": "20000000-0000-4000-8000-000000000008", "input": map[string]any{}})
	if !a.OK || len(a.Result.Templates) != 2 || a.Result.Templates[0].Name != "Children notice" || a.Result.Templates[1].Name != "Letter" ||
		a.Result.Templates[1].TemplateID != letter.ID || a.Result.Templates[1].Kind != "template" || a.Result.Templates[1].PracticeAreaIDs == nil {
		t.Fatalf("list_templates: %s", a.raw)
	}
}

// MOD-DOC-43: an unfilled token is missing_input naming it and publishes nothing; the
// same request_id with the value then succeeds. With two clients, one answer lists the
// client choice and the other missing values. A choice question comes back with its
// options and a yes or no question takes "yes". A sent value is in no module table, log
// line or core event, after a refusal and after a success.
func TestMODDOC43ContractMissingInput(t *testing.T) {
	k := linked(t)
	k.needsGeneration()
	w := k.world()
	const typed = "Testvalue-4417"

	// One client: only the token is missing.
	school := k.template(coretest.Attorney, "School letter", docx(para("Dear {{client_full_name}},")+para("Re: {{school_name}}")), nil)
	files := k.Count(`SELECT count(*) FROM core.files`)
	const first = "30000000-0000-4000-8000-000000000001"
	a := k.refusal(k.call(coretest.Staff, "", "generate", request(first, school.ID, w.Matter, nil)), "missing_input")
	if len(a.Error.Missing) != 1 || a.Error.Missing[0].Token != "school_name" || a.Error.Missing[0].Label != "school_name" || a.Error.Missing[0].Type != "text" ||
		!a.Error.Missing[0].Required || a.Error.Missing[0].Choices == nil || len(a.Error.Missing[0].Choices) != 0 || !strings.Contains(a.Error.Message, "school_name") {
		t.Fatalf("missing school_name: %s", a.raw)
	}
	if k.Count(`SELECT count(*) FROM core.files`) != files || k.moduleCount(`SELECT count(*) FROM contract_requests`) != 0 {
		t.Fatal("a refused run published a file or kept its request row")
	}
	_, fileID := k.made(k.call(coretest.Staff, "", "generate", request(first, school.ID, w.Matter, map[string]string{"school_name": typed})), school.ID)
	if got := k.text(fileID); !strings.Contains(got, "Dear Avery Sample,") || !strings.Contains(got, "Re: "+typed) {
		t.Fatalf("text %q", got)
	}
	k.nowhere(typed)

	// Two clients and two questions: one answer lists everything to send.
	blake := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/contacts", map[string]any{"kind": "person", "given_name": "Blake", "family_name": "Sample"}))
	k.Admin.Must(http.StatusCreated, "POST", "/api/v1/matter-parties", map[string]any{"matter_id": w.Matter, "contact_id": blake, "role": "client"})
	notice := k.template(coretest.Attorney, "Notice", docx(para("Dear {{client_full_name}},")+para("Re: {{school_name}}")+para("Tone: {{ answers.tone }}")+
		para("{% if answers.urgent %}")+para("Urgent")+para("{% endif %}")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+notice.ID+"/questions", "", map[string]any{"questions": []map[string]any{
		{"name": "tone", "type": "choice", "label": "Tone of the notice", "required": true, "options": []string{"formal", "friendly"}},
		{"name": "urgent", "type": "yes_no", "label": "Is it urgent?"},
	}}), http.StatusOK)
	const second = "30000000-0000-4000-8000-000000000002"
	const other = "Testvalue-9902"
	// A value sent correctly this time is still listed: nothing is kept between calls.
	a = k.refusal(k.call(coretest.Attorney, "", "generate", request(second, notice.ID, w.Matter, map[string]string{"school_name": other})), "missing_input")
	if len(a.Error.Missing) != 4 || a.Error.Missing[0].Token != "client_contact_id" {
		t.Fatalf("the full list, client first: %s", a.raw)
	}
	client := a.Error.Missing[0]
	if client.Label != "Client" || client.Type != "choice" || !client.Required || len(client.Choices) != 2 {
		t.Fatalf("client choice: %s", a.raw)
	}
	names := map[string]string{}
	for _, c := range client.Choices {
		names[c.Value] = c.Label
	}
	if names[w.Avery] != "Avery Sample" || names[blake] != "Blake Sample" {
		t.Fatalf("client choices: %s", a.raw)
	}
	if a.Error.Message != "Choose which client this document is for." {
		t.Errorf("message %q", a.Error.Message)
	}
	if _, ok := a.missing("school_name"); !ok {
		t.Fatalf("school_name isn't listed: %s", a.raw)
	}
	i, ok := a.missing("answers.tone")
	if !ok {
		t.Fatalf("answers.tone isn't listed: %s", a.raw)
	}
	if tone := a.Error.Missing[i]; tone.Label != "Tone of the notice" || tone.Type != "choice" || !tone.Required || len(tone.Choices) != 2 ||
		tone.Choices[0].Value != "formal" || tone.Choices[1].Value != "friendly" {
		t.Fatalf("the choice question: %s", a.raw)
	}
	i, ok = a.missing("answers.urgent")
	if !ok {
		t.Fatalf("answers.urgent isn't listed: %s", a.raw)
	}
	if urgent := a.Error.Missing[i]; urgent.Label != "Is it urgent?" || urgent.Type != "yes_no" || urgent.Required || len(urgent.Choices) != 0 {
		t.Fatalf("the yes or no question: %s", a.raw)
	}
	k.nowhere(other)
	if k.moduleCount(`SELECT count(*) FROM contract_requests WHERE request_id = $1`, second) != 0 {
		t.Fatal("a refused request kept its row")
	}

	// The client chosen but a required answer left out: still the full list.
	a = k.refusal(k.call(coretest.Attorney, "", "generate", request(second, notice.ID, w.Matter, map[string]string{"client_contact_id": blake, "school_name": other})), "missing_input")
	if len(a.Error.Missing) != 4 || !strings.Contains(a.Error.Message, "answers.tone") || strings.Contains(a.raw, other) {
		t.Fatalf("a missing answer: %s", a.raw)
	}

	_, fileID = k.made(k.call(coretest.Attorney, "", "generate", request(second, notice.ID, w.Matter, map[string]string{
		"client_contact_id": blake, "school_name": other, "answers.tone": "formal", "answers.urgent": "yes"})), notice.ID)
	got := k.text(fileID)
	for _, want := range []string{"Dear Blake Sample,", "Re: " + other, "Tone: formal", "Urgent"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the draft lacks %q: %q", want, got)
		}
	}
	k.nowhere(other)
	k.nowhere(typed)
}

// MOD-DOC-44: the same request_id sent twice, or twice at once, makes one run and one
// file and returns the same ids; for another matter it is invalid_input; a request with
// no run is taken over once it is ten minutes old and answers unavailable before that.
func TestMODDOC44ContractRepeats(t *testing.T) {
	k := linked(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Letter", docx(para("Dear {{client_full_name}},")), nil)
	madeFiles := func() int { return k.moduleCount(`SELECT count(*) FROM generated_files`) }
	runs := func() int { return k.moduleCount(`SELECT count(*) FROM generation_runs`) }

	const once = "40000000-0000-4000-8000-000000000001"
	run1, file1 := k.made(k.call(coretest.Staff, "", "generate", request(once, tm.ID, w.Matter, nil)), tm.ID)
	// The repeat is another person's: the first result comes back, with the file's name
	// as the core holds it now.
	again := k.call(coretest.Attorney, "", "generate", request(once, tm.ID, w.Matter, nil))
	run2, file2 := k.made(again, tm.ID)
	if run2 != run1 || file2 != file1 || madeFiles() != 1 || runs() != 1 {
		t.Fatalf("a repeat made a second document: %s", again.raw)
	}
	if n := k.Count(`SELECT count(*) FROM core.events WHERE action = 'documents.generated' AND matter_id = $1`, w.Matter); n != 1 {
		t.Fatalf("%d documents.generated events after a repeat", n)
	}
	// The same request_id for another matter, or another template, is refused, and so
	// is a repeat by someone who can't open the matter.
	k.refusal(k.call(coretest.Staff, "", "generate", request(once, tm.ID, k.Open, nil)), "invalid_input")
	k.refusal(k.call(coretest.ClientRole, "", "generate", request(once, tm.ID, w.Matter, nil)), "not_allowed")
	if madeFiles() != 1 || runs() != 1 {
		t.Fatal("a refused repeat made a document")
	}

	// Two calls at once make one file. The loser gets the same ids or is told to try
	// again; either way a later repeat gets the one result.
	const twice = "40000000-0000-4000-8000-000000000002"
	toks := []string{k.ContextFor(coretest.Staff, consumerID, ""), k.ContextFor(coretest.Attorney, consumerID, "")}
	resps := make([]coretest.Resp, len(toks))
	var wg sync.WaitGroup
	for i, tok := range toks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resps[i] = k.callTok(tok, "generate", request(twice, tm.ID, w.Matter, nil))
		}()
	}
	wg.Wait()
	var won string
	for _, r := range resps {
		a := k.read(r)
		switch {
		case a.OK:
			_, id := k.made(a, tm.ID)
			if won != "" && won != id {
				t.Fatalf("two calls at once made two files: %s and %s", won, id)
			}
			won = id
		case a.Error.Code != "unavailable":
			t.Fatalf("a call made at once: %s", a.raw)
		}
	}
	if won == "" {
		t.Fatal("neither call made the document")
	}
	if _, id := k.made(k.call(coretest.Staff, "", "generate", request(twice, tm.ID, w.Matter, nil)), tm.ID); id != won || madeFiles() != 2 || runs() != 2 {
		t.Fatalf("two calls at once made %d files in %d runs", madeFiles(), runs())
	}

	// A request another call claimed and never finished: unavailable while it is fresh,
	// taken over once it is ten minutes old.
	db := k.ModuleDB(documents.ID)
	const fresh, stale = "40000000-0000-4000-8000-000000000003", "40000000-0000-4000-8000-000000000004"
	now := time.Now().Unix()
	for id, at := range map[string]int64{fresh: now - 60, stale: now - 601} {
		if _, err := db.Exec(`INSERT INTO contract_requests (consumer, request_id, run_id, matter_id, template_id, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			consumerID, id, "run-never-made-"+id, w.Matter, tm.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	if a := k.refusal(k.call(coretest.Staff, "", "generate", request(fresh, tm.ID, w.Matter, nil)), "unavailable"); !strings.Contains(a.Error.Message, "still being made") {
		t.Errorf("a fresh request: %s", a.raw)
	}
	if madeFiles() != 2 || k.moduleCount(`SELECT count(*) FROM contract_requests WHERE request_id = $1 AND run_id = $2`, fresh, "run-never-made-"+fresh) != 1 {
		t.Fatal("a fresh request was taken over")
	}
	run4, _ := k.made(k.call(coretest.Staff, "", "generate", request(stale, tm.ID, w.Matter, nil)), tm.ID)
	if madeFiles() != 3 || k.moduleCount(`SELECT count(*) FROM contract_requests WHERE request_id = $1 AND run_id = $2`, stale, run4) != 1 {
		t.Fatal("an old request with no run wasn't taken over")
	}
}

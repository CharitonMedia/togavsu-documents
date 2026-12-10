package documents

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/forms"
)

// Template questions (PRD 12.6). A template or a package carries its own questions,
// built on the core's forms kit. A template reads an answer as answers.<name>. Answers
// are used for one run and never stored, logged or put in an event: only question names
// and reasons go into a failed run's report.

// Question types, as the template page offers them.
const (
	qText     = "text"
	qLongText = "long_text"
	qNumber   = "number"
	qMoney    = "money"
	qDate     = "date"
	qYesNo    = "yes_no"
	qChoice   = "choice"
	qGroup    = "group"
)

// questionTypes are the types in the order the template page lists them, with labels.
var questionTypes = []struct{ Key, Label string }{
	{qText, "Text"}, {qLongText, "Long text"}, {qNumber, "Number"}, {qMoney, "Money"}, {qDate, "Date"},
	{qYesNo, "Yes or no"}, {qChoice, "Choice"}, {qGroup, "Repeating group"},
}

// conditionOps are the forms kit operators a question's condition may use, with the
// words the template page shows.
var conditionOps = []struct{ Key, Label string }{
	{string(forms.OpEq), "is"}, {string(forms.OpNeq), "is not"}, {string(forms.OpIn), "is one of (comma separated)"},
	{string(forms.OpExists), "is answered"}, {string(forms.OpNotExists), "is not answered"},
	{string(forms.OpGt), "is more than"}, {string(forms.OpLt), "is less than"},
	{string(forms.OpGte), "is at least"}, {string(forms.OpLte), "is at most"},
	{string(forms.OpCountEq), "has this many entries"}, {string(forms.OpCountGt), "has more entries than"},
	{string(forms.OpCountLt), "has fewer entries than"},
}

// Question is one question a template or package asks on the assemble page.
type Question struct {
	Name     string           `json:"name"`
	Type     string           `json:"type" enum:"text,long_text,number,money,date,yes_no,choice,group"`
	Label    string           `json:"label"`
	Help     string           `json:"help,omitempty"`
	Required bool             `json:"required,omitempty"`
	Options  []string         `json:"options,omitempty"`
	When     *forms.Condition `json:"when,omitempty"`
	// Fields are a repeating group's row questions.
	Fields []Question `json:"fields,omitempty"`
}

var questionName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// reservedNames can't be question names: the loop variable, and the names the
// assemble and test forms already post beside the questions' inputs.
var reservedNames = map[string]bool{"loop": true, "answers": true, "values": true, "context": true, "matter_id": true,
	"template_id": true, "package_id": true, "client_contact_id": true, "served_party_id": true, "document_title": true,
	"filing_date": true, "q": true}

func typeKnown(t string) bool {
	for _, q := range questionTypes {
		if q.Key == t {
			return true
		}
	}
	return false
}

func opKnown(op forms.Op) bool {
	for _, o := range conditionOps {
		if o.Key == string(op) {
			return true
		}
	}
	return false
}

// checkQuestions cleans a question list and lists every problem in plain words. An
// empty list is fine.
func checkQuestions(qs []Question) ([]Question, []string) {
	var problems []string
	out := cleanLevel(qs, "", &problems)
	return out, problems
}

func cleanLevel(qs []Question, group string, problems *[]string) []Question {
	where := func(q Question) string {
		if group != "" {
			return "In the group " + group + ", the question " + q.Name
		}
		return "The question " + q.Name
	}
	seen := map[string]bool{}
	out := []Question{}
	for _, q := range qs {
		q.Name = strings.TrimSpace(q.Name)
		q.Label = strings.TrimSpace(q.Label)
		q.Help = strings.TrimSpace(q.Help)
		if q.Type == "" {
			q.Type = qText
		}
		switch {
		case q.Name == "":
			*problems = append(*problems, "Every question needs a name.")
			continue
		case !questionName.MatchString(q.Name):
			*problems = append(*problems, "The name "+strconv.Quote(q.Name)+" can only use lower-case letters, digits and underscores, starting with a letter.")
			continue
		case reservedNames[q.Name]:
			*problems = append(*problems, "The name "+q.Name+" is used by templates already. Pick another name.")
			continue
		case seen[q.Name]:
			*problems = append(*problems, where(q)+" is listed twice. Each name can be used once.")
			continue
		}
		if !typeKnown(q.Type) {
			*problems = append(*problems, where(q)+" has a type this module doesn't know.")
		}
		if q.Label == "" {
			*problems = append(*problems, where(q)+" needs a label.")
		}
		var opts []string
		for _, o := range q.Options {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		q.Options = nil
		if q.Type == qChoice {
			if len(opts) == 0 {
				*problems = append(*problems, where(q)+" is a choice and needs at least one option.")
			}
			q.Options = opts
		}
		if q.Type == qGroup {
			if group != "" {
				*problems = append(*problems, where(q)+" is a group inside a group. Groups can't be nested.")
			} else if len(q.Fields) == 0 {
				*problems = append(*problems, where(q)+" is a repeating group and needs at least one question in it.")
			}
			q.Fields = cleanLevel(q.Fields, q.Name, problems)
		} else {
			if len(q.Fields) > 0 {
				*problems = append(*problems, where(q)+" isn't a repeating group, so it can't hold other questions. Make it a repeating group or clear In group on its questions.")
			}
			q.Fields = nil
		}
		if q.When != nil {
			if q.When.Field == "" && q.When.Op == "" {
				q.When = nil
			} else if !seen[q.When.Field] {
				*problems = append(*problems, where(q)+" depends on "+strconv.Quote(q.When.Field)+", which isn't a question listed before it.")
			} else if !opKnown(q.When.Op) {
				*problems = append(*problems, where(q)+" has a condition this module doesn't know.")
			}
		}
		seen[q.Name] = true
		out = append(out, q)
	}
	return out
}

// field is the question as a forms kit field. Money is a number the kit checks as
// one; the module keeps it to cents.
func (q Question) field() forms.Field {
	f := forms.Field{ID: q.Name, Label: q.Label, Help: q.Help, Required: q.Required, When: q.When}
	switch q.Type {
	case qLongText:
		f.Type = forms.TypeTextarea
	case qNumber, qMoney:
		f.Type = forms.TypeNumber
	case qDate:
		f.Type = forms.TypeDate
	case qYesNo:
		f.Type = forms.TypeBoolean
		// A box left clear is an answer of no, so required means nothing here.
		f.Required = false
	case qChoice:
		f.Type = forms.TypeSelect
		for _, o := range q.Options {
			f.Options = append(f.Options, forms.Option{Value: o})
		}
	case qGroup:
		f.Type = forms.TypeRepeating
		for _, sub := range q.Fields {
			f.Fields = append(f.Fields, sub.field())
		}
		if q.Required {
			min := float64(one)
			f.Min = &min
		}
	default:
		f.Type = forms.TypeText
	}
	return f
}

// questionForm is the questions as one forms kit form.
func questionForm(qs []Question) forms.Form {
	var fields []forms.Field
	for _, q := range qs {
		fields = append(fields, q.field())
	}
	return forms.Form{ID: "questions", Tracks: []forms.Track{{ID: "all", Screens: []forms.Screen{{ID: "all", Fields: fields}}}}}
}

// answerPrefix is how a template reads an answer, and how a problem with one is named.
const answerPrefix = "answers."

// formAnswers reads the questions' answers from a form post: each question's input is
// named by the question, as the forms kit renders it. Reserved names keep them apart
// from the form's other fields, and the kit reads only the questions' own inputs.
func formAnswers(qs []Question, posted map[string][]string) forms.Answers {
	return forms.ParseFormAnswers(questionForm(qs), posted)
}

// jsonAnswers reads answers sent as JSON: answers.<name> is the value itself, and a
// group is a list of objects keyed by its row questions' names.
func jsonAnswers(qs []Question, raw map[string]any) forms.Answers {
	out := forms.Answers{}
	for _, q := range qs {
		v, ok := raw[q.Name]
		if !ok {
			continue
		}
		out[q.Name] = jsonAnswer(q, v)
	}
	return out
}

func jsonAnswer(q Question, v any) forms.Answer {
	switch q.Type {
	case qGroup:
		list, ok := v.([]any)
		if !ok {
			return forms.Answer{Value: v}
		}
		rows := []map[string]forms.Answer{}
		for _, item := range list {
			m, _ := item.(map[string]any)
			row := map[string]forms.Answer{}
			for _, sub := range q.Fields {
				if sv, ok := m[sub.Name]; ok {
					row[sub.Name] = jsonAnswer(sub, sv)
				}
			}
			rows = append(rows, row)
		}
		return forms.Answer{Value: rows}
	case qNumber, qMoney:
		if s, ok := v.(string); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(s), float64Bits); err == nil {
				return forms.Answer{Value: f}
			}
			if strings.TrimSpace(s) == "" {
				return forms.Answer{}
			}
		}
	case qYesNo:
		if s, ok := v.(string); ok {
			return forms.Answer{Value: s == "true" || s == "yes" || s == "on" || s == "1"}
		}
	}
	return forms.Answer{Value: v}
}

// checkAnswers validates answers against the questions and returns each problem as a
// Missing row naming the template or package that asks, the question path and the
// reason, never the value.
func checkAnswers(qs []Question, ans forms.Answers, owners map[string]Template) []Missing {
	var out []Missing
	miss := func(field, reason string) {
		root, _ := splitRoot(field)
		o := owners[root]
		out = append(out, Missing{TemplateID: o.ID, TemplateName: o.Name, Token: answerPrefix + field, Reason: reason})
	}
	for _, is := range forms.Validate(questionForm(qs), ans, forms.AudienceStaff) {
		miss(is.Field, issueReason(is))
	}
	// Money is kept to cents, at the top level and in each entry of a repeating group,
	// for every question its condition shows. A group's problem names the entry's path,
	// as the kit names its other problems: answers.<group>[<n>].<question>.
	for _, q := range qs {
		if !forms.Eval(q.When, ans) {
			continue
		}
		switch q.Type {
		case qMoney:
			if pastCents(ans.Get(q.Name)) {
				miss(q.Name, moneyReason)
			}
		case qGroup:
			for i, row := range ans.Get(q.Name).RowsValue() {
				ra := forms.Answers(row)
				for _, sub := range q.Fields {
					if sub.Type == qMoney && forms.Eval(sub.When, ra) && pastCents(ra.Get(sub.Name)) {
						miss(q.Name+"["+strconv.Itoa(i)+"]."+sub.Name, moneyReason)
					}
				}
			}
		}
	}
	return out
}

const moneyReason = "money has at most two decimal places"

// pastCents is a money answer with more than two decimal places.
func pastCents(a forms.Answer) bool {
	n, ok := a.FloatValue()
	return ok && math.Abs(n*float64(hundred)-math.Round(n*float64(hundred))) > centSlack
}

func issueReason(is forms.Issue) string {
	switch is.Code {
	case "required":
		return "an answer is required"
	case "number":
		return "the answer is not a number"
	case "date":
		return "the answer is not a date; use YYYY-MM-DD"
	case "option":
		return "the answer is not one of the choices"
	}
	// The kit's other messages name the rule, never the answer.
	return is.Message
}

// answerValues turns validated answers into the values a template reads as answers:
// text, long text, choice and date are text (dates as YYYY-MM-DD), numbers are whole
// numbers or decimals, money is a decimal kept to cents, yes or no is true or false, and
// a repeating group is a list of objects. A question nobody answered, or one its
// condition hides, is none; a group with no entries is an empty list.
func answerValues(qs []Question, ans forms.Answers) map[string]any {
	out := map[string]any{}
	for _, q := range qs {
		a := ans.Get(q.Name)
		if !forms.Eval(q.When, ans) {
			a = forms.Answer{}
		}
		out[q.Name] = answerValue(q, a)
	}
	return out
}

func answerValue(q Question, a forms.Answer) any {
	switch q.Type {
	case qGroup:
		rows := []any{}
		for _, row := range a.RowsValue() {
			ra := forms.Answers(row)
			m := map[string]any{}
			for _, sub := range q.Fields {
				sa := ra.Get(sub.Name)
				if !forms.Eval(sub.When, ra) {
					sa = forms.Answer{}
				}
				m[sub.Name] = answerValue(sub, sa)
			}
			rows = append(rows, m)
		}
		return rows
	case qYesNo:
		return a.BoolValue()
	case qNumber:
		n, ok := a.FloatValue()
		if !ok {
			return nil
		}
		return number(n)
	case qMoney:
		n, ok := a.FloatValue()
		if !ok {
			return nil
		}
		return math.Round(n*float64(hundred)) / float64(hundred)
	}
	s := strings.TrimSpace(a.StringValue())
	if s == "" {
		return nil
	}
	return a.StringValue()
}

// number is a whole number as an integer and anything else as a decimal, the way a
// JSON value reads in Python.
func number(n float64) any {
	if n == math.Trunc(n) && math.Abs(n) < maxExactInt {
		return int64(n)
	}
	return n
}

// Saving questions.

// questionsInput is the JSON body of a questions save.
type questionsInput struct {
	Questions []Question `json:"questions"`
}

// questionRows reads the template page's question rows: q.<n>.<part> inputs. A row
// with a blank name is skipped, and a row whose remove box is ticked is dropped. A row
// that names a group puts its question in that group.
func questionRows(form map[string][]string) []Question {
	idx := map[int]bool{}
	for k := range form {
		rest, ok := strings.CutPrefix(k, "q.")
		if !ok {
			continue
		}
		n, _, ok := strings.Cut(rest, ".")
		if !ok {
			continue
		}
		if i, err := strconv.Atoi(n); err == nil && i >= zero && i <= forms.MaxRepeatingIndex {
			idx[i] = true
		}
	}
	var order []int
	for i := range idx {
		order = append(order, i)
	}
	sort.Ints(order)
	get := func(i int, part string) string {
		v := form["q."+strconv.Itoa(i)+"."+part]
		if len(v) == 0 {
			return ""
		}
		return v[len(v)-1]
	}
	var top []Question
	type member struct {
		group string
		q     Question
	}
	var members []member
	for _, i := range order {
		if get(i, "remove") != "" || strings.TrimSpace(get(i, "name")) == "" {
			continue
		}
		q := Question{Name: get(i, "name"), Type: get(i, "type"), Label: get(i, "label"), Help: get(i, "help"),
			Required: get(i, "required") == "true"}
		for _, o := range strings.Split(get(i, "options"), ",") {
			if o = strings.TrimSpace(o); o != "" {
				q.Options = append(q.Options, o)
			}
		}
		if f := strings.TrimSpace(get(i, "when_field")); f != "" {
			q.When = &forms.Condition{Op: forms.Op(get(i, "when_op")), Field: f, Value: conditionValue(forms.Op(get(i, "when_op")), get(i, "when_value"))}
		}
		if g := strings.TrimSpace(get(i, "group")); g != "" {
			members = append(members, member{group: g, q: q})
			continue
		}
		top = append(top, q)
	}
	for _, m := range members {
		found := false
		for i := range top {
			if top[i].Name == m.group {
				top[i].Fields = append(top[i].Fields, m.q)
				found = true
			}
		}
		if !found {
			// Keep it, so the save names the problem instead of dropping the question.
			top = append(top, Question{Name: m.group, Type: qGroup, Label: "", Fields: []Question{m.q}})
		}
	}
	return top
}

// conditionValue reads the condition's value as typed: a list for "is one of", a
// number when it reads as one, true or false, or text.
func conditionValue(op forms.Op, s string) any {
	s = strings.TrimSpace(s)
	switch op {
	case forms.OpExists, forms.OpNotExists:
		return nil
	case forms.OpIn:
		var out []any
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	switch strings.ToLower(s) {
	case "true", "yes":
		return true
	case "false", "no":
		return false
	}
	if f, err := strconv.ParseFloat(s, float64Bits); err == nil {
		return f
	}
	return s
}

// readQuestions reads a save's questions from JSON or from the template page's rows.
func readQuestions(r *http.Request) ([]Question, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in questionsInput
		if err := bind(r, &in); err != nil {
			return nil, err
		}
		return in.Questions, nil
	}
	if err := parseForm(r); err != nil {
		return nil, unprocessable("the form could not be read", nil)
	}
	return questionRows(r.Form), nil
}

func questionsError(problems []string) error {
	return unprocessable("The questions were not saved. "+strings.Join(problems, " "), map[string]any{"problems": problems})
}

// questionTables are where a template's and a package's questions are kept, by owner
// kind: the table and its key column.
var questionTables = map[string]struct{ table, key string }{
	"templates": {"template_questions", "template_id"},
	"packages":  {"package_questions", "package_id"},
}

// saveQuestions replaces a template's or package's questions.
func (s *Server) saveQuestions(owner string) func(http.ResponseWriter, *http.Request, viewer) {
	return func(w http.ResponseWriter, r *http.Request, v viewer) {
		id := r.PathValue("id")
		if err := s.ownerExists(r.Context(), owner, id); err != nil {
			s.fail(w, r, err)
			return
		}
		qs, err := readQuestions(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		clean, problems := checkQuestions(qs)
		if len(problems) > 0 {
			s.fail(w, r, questionsError(problems))
			return
		}
		raw, err := json.Marshal(clean)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		t := questionTables[owner]
		if _, err := s.c.DB.ExecContext(r.Context(), `INSERT INTO `+t.table+` (`+t.key+`, questions, updated_at) VALUES ($1, $2, $3)
ON CONFLICT (`+t.key+`) DO UPDATE SET questions = EXCLUDED.questions, updated_at = EXCLUDED.updated_at`, id, raw, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
		s.done(w, r, http.StatusOK, map[string]any{"id": id, "questions": clean})
	}
}

// ownerExists is a 404 for a template or package the module doesn't hold.
func (s *Server) ownerExists(ctx context.Context, owner, id string) error {
	if owner == "packages" {
		_, err := s.pkg(ctx, id)
		return err
	}
	_, err := s.template(ctx, id)
	return err
}

// questionsOf reads the questions kept for a template or package; none is an empty
// list.
func (s *Server) questionsOf(ctx context.Context, owner, id string) ([]Question, error) {
	t := questionTables[owner]
	var raw []byte
	err := s.c.DB.QueryRowContext(ctx, `SELECT questions FROM `+t.table+` WHERE `+t.key+` = $1`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []Question{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Question{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("documents: questions of %s %s: %w", owner, id, err)
	}
	return out, nil
}

func (s *Server) getQuestions(owner string) func(http.ResponseWriter, *http.Request, viewer) {
	return func(w http.ResponseWriter, r *http.Request, v viewer) {
		id := r.PathValue("id")
		if err := s.ownerExists(r.Context(), owner, id); err != nil {
			s.fail(w, r, err)
			return
		}
		qs, err := s.questionsOf(r.Context(), owner, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "questions": qs})
	}
}

// runQuestions are a run's questions: the package's own first, then each template's,
// in order. A name already asked is asked once.
func (s *Server) runQuestions(ctx context.Context, pkgID string, ts []Template) ([]Question, map[string]Template, error) {
	var out []Question
	owner := map[string]Template{}
	seen := map[string]bool{}
	add := func(qs []Question, t Template) {
		for _, q := range qs {
			if !seen[q.Name] {
				seen[q.Name] = true
				out = append(out, q)
				owner[q.Name] = t
			}
		}
	}
	if pkgID != "" {
		qs, err := s.questionsOf(ctx, "packages", pkgID)
		if err != nil {
			return nil, nil, err
		}
		p, _ := s.pkg(ctx, pkgID)
		add(qs, Template{Name: p.Name})
	}
	for _, t := range ts {
		qs, err := s.questionsOf(ctx, "templates", t.ID)
		if err != nil {
			return nil, nil, err
		}
		add(qs, t)
	}
	return out, owner, nil
}

// Rendering questions on the assemble and test pages.

// questionsHTML renders the questions with the forms kit, each input named by its
// question. Every
// question shows; a condition is described in its help and applied when the form is
// sent, so a person can answer in one pass without scripts.
func questionsHTML(qs []Question, ans forms.Answers) (template.HTML, error) {
	if len(qs) == 0 {
		return "", nil
	}
	var fields []forms.Field
	for _, q := range qs {
		fields = append(fields, shown(q, qs))
	}
	var buf bytes.Buffer
	if err := forms.RenderScreen(&buf, forms.Screen{ID: "questions", Fields: fields}, ans, forms.AudienceStaff,
		forms.RenderOptions{}); err != nil {
		return "", err
	}
	// The kit's output escapes every label, help text and value it writes.
	return template.HTML(buf.String()), nil //nolint:gosec // escaped by the forms kit
}

// shown is the question as rendered: no condition, with the condition in its help.
func shown(q Question, level []Question) forms.Field {
	f := q.field()
	f.When = nil
	if q.When != nil {
		label := q.When.Field
		for _, o := range level {
			if o.Name == q.When.Field {
				label = o.Label
			}
		}
		note := "Used only when " + label + " " + opWords(q.When.Op)
		if q.When.Op != forms.OpExists && q.When.Op != forms.OpNotExists {
			note += " " + conditionText(q.When.Value)
		}
		note += "."
		if f.Help != "" {
			f.Help += " " + note
		} else {
			f.Help = note
		}
	}
	if q.Type == qGroup {
		f.Fields = nil
		for _, sub := range q.Fields {
			f.Fields = append(f.Fields, shown(sub, q.Fields))
		}
	}
	return f
}

func opWords(op forms.Op) string {
	for _, o := range conditionOps {
		if o.Key == string(op) {
			return strings.TrimSuffix(o.Label, " (comma separated)")
		}
	}
	return string(op)
}

func conditionText(v any) string {
	switch t := v.(type) {
	case bool:
		if t {
			return "yes"
		}
		return "no"
	case []any:
		var parts []string
		for _, p := range t {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, ", ")
	case float64:
		return strconv.FormatFloat(t, 'f', -1, float64Bits)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// QuestionRow is one row of the template page's question editor.
type QuestionRow struct {
	Index                        int
	Name, Type, Label, Help      string
	Required                     bool
	Options                      string
	Group                        string
	WhenField, WhenOp, WhenValue string
}

// editorRows flattens questions into editor rows, with blank rows to add more.
func editorRows(qs []Question) []QuestionRow {
	var out []QuestionRow
	add := func(q Question, group string) {
		r := QuestionRow{Index: len(out), Name: q.Name, Type: q.Type, Label: q.Label, Help: q.Help, Required: q.Required,
			Options: strings.Join(q.Options, ", "), Group: group}
		if q.When != nil {
			r.WhenField, r.WhenOp = q.When.Field, string(q.When.Op)
			if q.When.Op != forms.OpExists && q.When.Op != forms.OpNotExists {
				r.WhenValue = conditionText(q.When.Value)
			}
		}
		out = append(out, r)
	}
	for _, q := range qs {
		add(q, "")
		for _, sub := range q.Fields {
			add(sub, q.Name)
		}
	}
	for range three {
		out = append(out, QuestionRow{Index: len(out), Type: qText})
	}
	return out
}

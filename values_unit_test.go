package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/forms"
)

// oneX are 1.x template bodies: tokens split across runs, in a table, with line breaks
// and XML characters in values, in a header and footer.
func oneXBodies(t *testing.T) [][]byte {
	t.Helper()
	table := `<w:tbl><w:tr><w:tc>` + para("{{client_full_name}}") + `</w:tc><w:tc>` + para("{{matter_", "number}}") + `</w:tc></w:tr></w:tbl>`
	return [][]byte{
		makeDOCX(t, para("Dear {{ client_first_name }},")+para("{{matter", "_name}} in {{matter_court}}")+table, nil),
		makeDOCX(t, para("{{firm_address}}")+para("Re: {{school_name}} and {{x:y}}"), map[string]string{
			"word/header1.xml": hdrPart(para("{{matter_case_number}}")), "word/footer1.xml": ftrPart(para("{{today_long}}"))}),
		makeDOCX(t, para("{{slot:caption}}")+para("{{document_title}}"), nil),
	}
}

var oneXValues = map[string]string{
	"client_first_name": "Avery", "matter_name": "Sample v. Placeholder & Co <x>", "matter_court": "District Court",
	"client_full_name": "Avery Sample", "matter_number": "2026-0001", "firm_address": "1 Main St\nSuite 2\r\nTestville",
	"school_name": "Testcounty Elementary", "x:y": "typed", "matter_case_number": "CV-26-001", "today_long": "November 12, 2026",
	"document_title": "Petition",
}

// MOD-TPL-02: a 1.x template fills to the same bytes through the value fill as through
// 1.x's token fill, and the name scan finds the same tokens 1.x found.
func TestMODTPL02SameOutputAs1x(t *testing.T) {
	for i, body := range oneXBodies(t) {
		old, err := readDOCX(body)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := usedNames.UsedNames(old), old.tokens(); !reflect.DeepEqual(got, want) {
			t.Fatalf("body %d: names %v, 1.x tokens %v", i, got, want)
		}
		old.fill(func(n string) (string, bool) { v, ok := oneXValues[n]; return v, ok })
		want, _ := old.bytes()

		d, _ := readDOCX(body)
		vals := map[string]any{}
		for k, v := range oneXValues {
			vals[k] = v
		}
		if err := renderDoc(d, vals); err != nil {
			t.Fatalf("body %d: %v", i, err)
		}
		got, _ := d.bytes()
		if !bytes.Equal(got, want) {
			t.Fatalf("body %d: the output differs from 1.x", i)
		}
	}
}

func TestRenderPathsAndText(t *testing.T) {
	vals := map[string]any{
		"client":  map[string]any{"full_name": "Avery Sample", "custom": map[string]any{"school": "Testcounty High"}},
		"parties": []any{map[string]any{"full_name": "Avery Sample"}, map[string]any{"full_name": "Riley Placeholder"}},
		"answers": map[string]any{"count": int64(2), "fee": 1250.5, "whole": 3.0, "ok": true, "none": nil, "tiny": 0.00001,
			"list": []any{"a", "b'c"}},
	}
	d, _ := readDOCX(makeDOCX(t, para("{{ client.full_name }}|{{client.custom.school}}|{{ parties[1].full_name }}|{{ parties[-2].full_name }}")+
		para("{{answers.count}}|{{answers.fee}}|{{answers.whole}}|{{answers.ok}}|{{answers.none}}|{{answers.tiny}}|{{answers.list}}"), nil))
	if err := renderDoc(d, vals); err != nil {
		t.Fatal(err)
	}
	b, _ := d.bytes()
	got := docText(t, b, documentPart)
	want := "Avery Sample|Testcounty High|Riley Placeholder|Avery Sample\n2|1250.5|3.0|True|None|1e-05|['a', \"b'c\"]"
	if strings.TrimSpace(got) != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// MOD-TPL-11 (the fill's half): a name that isn't in the values stops the fill, naming
// the name and the paragraph's opening words, and leaves the document as it was.
func TestMODTPL11UndefinedStops(t *testing.T) {
	body := makeDOCX(t, para("Client SSN on file: {{ client.identifier }} for the record"), nil)
	d, _ := readDOCX(body)
	err := renderDoc(d, map[string]any{"client": map[string]any{"full_name": "Avery Sample"}})
	var ue *undefinedError
	if !errors.As(err, &ue) || ue.Name != "client.identifier" || !strings.HasPrefix(ue.Para, "Client SSN on file:") {
		t.Fatalf("err %v", err)
	}
	after, _ := d.bytes()
	same, _ := readDOCX(body)
	before, _ := same.bytes()
	if !bytes.Equal(after, before) {
		t.Fatal("a stopped fill changed the document")
	}
	// Index past the end, an attribute of text, and a missing root are undefined too.
	for _, expr := range []string{"{{ parties[3].full_name }}", "{{ client.full_name.first }}", "{{ nobody }}"} {
		d, _ := readDOCX(makeDOCX(t, para(expr), nil))
		if err := renderDoc(d, map[string]any{"client": map[string]any{"full_name": "A"}, "parties": []any{}}); !errors.As(err, &ue) {
			t.Fatalf("%s: %v", expr, err)
		}
	}
}

// MOD-TPL-10 (the fill's half): a for block over a repeating group's entries writes
// one paragraph per entry, in order, with loop values.
func TestMODTPL10ForBlockPerEntry(t *testing.T) {
	d, _ := readDOCX(makeDOCX(t, para("Children:")+para("{% for child in answers.children %}")+
		para("{{ loop.index }}. {{ child.name }}, born {{ child.birth_date }}")+para("{% endfor %}")+para("End."), nil))
	vals := map[string]any{"answers": map[string]any{"children": []any{
		map[string]any{"name": "Jordan Sample", "birth_date": "2015-03-01"},
		map[string]any{"name": "Riley Sample", "birth_date": "2018-07-09"},
	}}}
	if err := renderDoc(d, vals); err != nil {
		t.Fatal(err)
	}
	b, _ := d.bytes()
	got := strings.TrimSpace(docText(t, b, documentPart))
	want := "Children:\n1. Jordan Sample, born 2015-03-01\n2. Riley Sample, born 2018-07-09\nEnd."
	if got != want {
		t.Fatalf("got %q", got)
	}
	// No entries: the block writes nothing and its control paragraphs go.
	d, _ = readDOCX(makeDOCX(t, para("A")+para("{% for c in answers.children %}")+para("{{ c.name }}")+para("{% endfor %}")+para("B"), nil))
	if err := renderDoc(d, map[string]any{"answers": map[string]any{"children": []any{}}}); err != nil {
		t.Fatal(err)
	}
	b, _ = d.bytes()
	if got := strings.TrimSpace(docText(t, b, documentPart)); got != "A\nB" {
		t.Fatalf("empty list: %q", got)
	}
}

// The interim fill refused these; the template language reads them now (PRD 12.3 and
// 12.4). An inline if renders as text; a for or endfor with no partner is a syntax
// error naming the tag, never printed.
func TestRenderRefusesOtherTags(t *testing.T) {
	vals := map[string]any{"answers": map[string]any{"ok": true, "children": []any{"a"}}}
	d, _ := readDOCX(makeDOCX(t, para("{% if answers.ok %}yes{% endif %}"), nil))
	if err := renderDoc(d, vals); err != nil {
		t.Fatal(err)
	}
	b, _ := d.bytes()
	if got := docText(t, b, documentPart); got != "yes" {
		t.Fatalf("inline if: %q", got)
	}
	for _, body := range []string{
		para("{% endfor %}"),
		para("{% for c in answers.children %}") + para("{{ c }}"),
		`<w:tbl><w:tr><w:tc>` + para("{% for c in answers.children %}") + `</w:tc></w:tr></w:tbl>`,
	} {
		d, _ := readDOCX(makeDOCX(t, body, nil))
		var se *syntaxError
		if err := renderDoc(d, vals); !errors.As(err, &se) || len(se.Problems) == 0 {
			t.Fatalf("%s: %v", body, err)
		}
	}
}

func TestUsedNames(t *testing.T) {
	d, _ := readDOCX(makeDOCX(t, para("{{ client.full_name }} {{matter_number}} {{ answers.children }} {{ answers.agree }}")+
		para("{% for child in parties_by_role.child %}")+para("{{ child.full_name }} {{ loop.index }} {{ school_name }}")+para("{% endfor %}")+
		para("{{slot:caption}}"), nil))
	got := usedNames.UsedNames(d)
	want := []string{"client", "matter_number", "answers.children", "answers.agree", "parties_by_role", "school_name"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestCheckQuestions(t *testing.T) {
	good := []Question{
		{Name: "has_kids", Type: qYesNo, Label: "Any children?"},
		{Name: "children", Type: qGroup, Label: "Children", When: &forms.Condition{Op: forms.OpEq, Field: "has_kids", Value: true},
			Fields: []Question{{Name: "name", Type: qText, Label: "Name", Required: true}, {Name: "born", Type: qDate, Label: "Born"}}},
		{Name: "court", Type: qChoice, Label: "Court", Options: []string{"District", " County ", ""}},
	}
	clean, problems := checkQuestions(good)
	if len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	if !reflect.DeepEqual(clean[2].Options, []string{"District", "County"}) {
		t.Fatalf("options %v", clean[2].Options)
	}
	bad := []Question{
		{Name: "", Label: "x"},
		{Name: "Bad-Name", Label: "x"},
		{Name: "values", Label: "x"},
		{Name: "a", Label: ""},
		{Name: "a", Label: "again"},
		{Name: "pick", Type: qChoice, Label: "Pick"},
		{Name: "g", Type: qGroup, Label: "G"},
		{Name: "h", Type: qGroup, Label: "H", Fields: []Question{{Name: "inner", Type: qGroup, Label: "I", Fields: []Question{{Name: "x", Label: "X"}}}}},
		{Name: "w", Label: "W", When: &forms.Condition{Op: forms.OpEq, Field: "later"}},
		{Name: "later", Label: "Later", Type: "rich"},
		{Name: "plain", Type: qText, Label: "Plain", Fields: []Question{{Name: "lost", Label: "Lost"}}},
	}
	_, problems = checkQuestions(bad)
	if len(problems) != len(bad) {
		t.Fatalf("%d problems for %d bad questions: %v", len(problems), len(bad), problems)
	}
}

// A question placed in a group that isn't a repeating group is refused by name, not
// dropped when the questions are saved.
func TestQuestionRowsInPlainQuestion(t *testing.T) {
	rows := questionRows(url.Values{
		"q.0.name": {"school"}, "q.0.type": {qText}, "q.0.label": {"School"},
		"q.1.name": {"grade"}, "q.1.type": {qText}, "q.1.label": {"Grade"}, "q.1.group": {"school"},
	})
	_, problems := checkQuestions(rows)
	if len(problems) != one || !strings.Contains(problems[0], "The question school isn't a repeating group") {
		t.Fatalf("problems %v", problems)
	}
}

// Answers become plain values: numbers as numbers, money to cents, dates as ISO text,
// yes or no as true or false, groups as lists of objects, and a question its condition
// hides as none.
func TestAnswerValues(t *testing.T) {
	qs, _ := checkQuestions([]Question{
		{Name: "count", Type: qNumber, Label: "Count"},
		{Name: "fee", Type: qMoney, Label: "Fee"},
		{Name: "when", Type: qDate, Label: "When"},
		{Name: "ok", Type: qYesNo, Label: "OK"},
		{Name: "note", Type: qLongText, Label: "Note"},
		{Name: "court", Type: qChoice, Label: "Court", Options: []string{"District", "County"}},
		{Name: "detail", Type: qText, Label: "Detail", When: &forms.Condition{Op: forms.OpEq, Field: "ok", Value: true}},
		{Name: "children", Type: qGroup, Label: "Children", Fields: []Question{{Name: "name", Type: qText, Label: "Name"}}},
	})
	posted := url.Values{
		"__present": {"count", "fee", "when", "ok", "note", "court", "detail", "children", "children[0].name", "children[1].name"},
		"count":     {"3"}, "fee": {"1250.50"}, "when": {"2026-12-01"}, "ok": {"false"}, "note": {"Line one\nLine two"},
		"court": {"County"}, "detail": {"hidden by the condition"},
		"children[0].__row": {""}, "children[0].name": {"Jordan Sample"}, "children[1].__row": {""}, "children[1].name": {"Riley Sample"},
		"template_id": {"not a question"},
	}
	ans := formAnswers(qs, posted)
	if m := checkAnswers(qs, ans, map[string]Template{}); len(m) != 0 {
		t.Fatalf("problems %v", m)
	}
	got := answerValues(qs, ans)
	want := map[string]any{"count": int64(3), "fee": 1250.5, "when": "2026-12-01", "ok": false, "note": "Line one\nLine two",
		"court": "County", "detail": nil,
		"children": []any{map[string]any{"name": "Jordan Sample"}, map[string]any{"name": "Riley Sample"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	// The same answers as JSON.
	ans = jsonAnswers(qs, map[string]any{"count": 3.0, "fee": "1250.50", "when": "2026-12-01", "ok": false, "note": "Line one\nLine two",
		"court": "County", "children": []any{map[string]any{"name": "Jordan Sample"}, map[string]any{"name": "Riley Sample"}}})
	if got := answerValues(qs, ans); !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON got %#v", got)
	}
	// Problems name the question and never the answer.
	bad := jsonAnswers(qs, map[string]any{"count": "many", "fee": 10.005, "court": "Supreme secret", "when": "12/01/2026"})
	ms := checkAnswers(qs, bad, map[string]Template{"count": {Name: "Petition"}})
	var names []string
	for _, m := range ms {
		names = append(names, m.Token)
		if strings.Contains(m.Reason, "Supreme secret") || strings.Contains(m.Reason, "12/01/2026") {
			t.Fatalf("a reason holds the answer: %v", m)
		}
	}
	for _, n := range []string{"answers.count", "answers.fee", "answers.court", "answers.when"} {
		found := false
		for _, g := range names {
			found = found || g == n
		}
		if !found {
			t.Fatalf("no problem for %s in %v", n, names)
		}
	}
}

// The template page's rows become questions, with groups and conditions.
func TestQuestionRows(t *testing.T) {
	form := url.Values{
		"q.0.name": {"has_kids"}, "q.0.type": {"yes_no"}, "q.0.label": {"Any children?"},
		"q.1.name": {"children"}, "q.1.type": {"group"}, "q.1.label": {"Children"}, "q.1.required": {"true"},
		"q.1.when_field": {"has_kids"}, "q.1.when_op": {"eq"}, "q.1.when_value": {"yes"},
		"q.2.name": {"name"}, "q.2.type": {"text"}, "q.2.label": {"Name"}, "q.2.group": {"children"},
		"q.3.name": {"court"}, "q.3.type": {"choice"}, "q.3.label": {"Court"}, "q.3.options": {"District, County"},
		"q.4.name": {"gone"}, "q.4.label": {"Gone"}, "q.4.remove": {"1"},
		"q.5.name": {""}, "q.5.type": {"text"},
	}
	qs := questionRows(form)
	clean, problems := checkQuestions(qs)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(clean) != 3 || clean[1].Name != "children" || len(clean[1].Fields) != 1 || clean[1].When.Value != true ||
		!reflect.DeepEqual(clean[2].Options, []string{"District", "County"}) {
		t.Fatalf("%+v", clean)
	}
	rows := editorRows(clean)
	if len(rows) != 4+3 || rows[2].Group != "children" || rows[1].WhenValue != "yes" {
		t.Fatalf("rows %+v", rows)
	}
}

// Staff can use an identifier returned by the core. An empty staff response is
// ambiguous on older cores, so it stays undefined, as do redacted values.
func TestIdentifierValueByRole(t *testing.T) {
	const num = "900-55-0042"
	for _, c := range []struct {
		roles []string
		raw   string
		want  any
		ok    bool
	}{
		{[]string{"staff"}, `"` + num + `"`, num, true},
		{[]string{"attorney"}, `{"redacted":false,"value":"` + num + `"}`, num, true},
		{[]string{"staff"}, `null`, nil, false},
		{[]string{"staff"}, `""`, nil, false},
		{[]string{"staff"}, ``, nil, false},
		{[]string{"attorney"}, `null`, nil, true},
		{[]string{"admin"}, ``, nil, true},
		{[]string{"staff"}, `{"redacted":true}`, nil, false},
		{[]string{"client"}, `null`, nil, false},
		{[]string{"accountant"}, `null`, nil, false},
	} {
		got, ok := valueBuilder{v: viewer{Roles: c.roles}}.identifier(json.RawMessage(c.raw))
		if got != c.want || ok != c.ok {
			t.Errorf("%v %s: got %v %v, want %v %v", c.roles, c.raw, got, ok, c.want, c.ok)
		}
	}
}

package documents

import (
	"errors"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-documents/internal/tmpl"
)

// Unit tests for the DOCX renderer beyond the conformance cases. All text is synthetic.

// MOD-TPL-02: a 1.x body renders the same through the engine as through the 1.x fill,
// so a template that gains one block tag keeps every other paragraph as it was.
func TestMODTPL02EngineMatches1xFill(t *testing.T) {
	bodies := []string{
		`<w:p><w:r><w:t>Client: {{client_full_name}}</w:t></w:r></w:p>`,
		`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:b/></w:rPr><w:t>{{matter_</w:t></w:r><w:r><w:t>number}}</w:t></w:r><w:r><w:t xml:space="preserve"> in {{county}}</w:t></w:r></w:p>`,
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>{{firm_name}}</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Plain cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/>`,
		`<w:p><w:r><w:t xml:space="preserve">A &amp; B {{client_full_name}} &lt;x&gt;</w:t></w:r><w:r><w:tab/><w:t>{{today_long}}</w:t></w:r></w:p>`,
	}
	vals := map[string]any{"client_full_name": "Avery Sample", "matter_number": "2026-0001", "county": "Testcounty",
		"firm_name": "Example Law LLC", "today_long": "December 9, 2026"}
	conv := map[string]any{}
	for k, v := range vals {
		conv[k] = tmpl.FromGo(v)
	}
	for _, body := range bodies {
		d, err := readDOCX(makeDOCX(t, body, nil))
		if err != nil {
			t.Fatal(err)
		}
		if !d.classic() {
			t.Fatalf("a 1.x body read as an engine template: %s", body)
		}
		x := string(d.parts[documentPart])
		engine, err := renderXML(documentPart, x, conv)
		if err != nil {
			t.Fatal(err)
		}
		if err := renderDoc(d, vals); err != nil {
			t.Fatal(err)
		}
		if got := string(d.parts[documentPart]); got != engine {
			t.Errorf("engine and 1.x fill differ\n1.x:    %s\nengine: %s", got, engine)
		}
	}
}

// MOD-TPL-02: a 1.x template keeps a paragraph whose token is empty, as 1.x did, and
// still fills {{name:format}} style tokens the 1.x way.
func TestMODTPL02ClassicKeepsEmptyTokenParagraph(t *testing.T) {
	body := `<w:p><w:r><w:t>{{client_address_line_2}}</w:t></w:r></w:p><w:p><w:r><w:t>End</w:t></w:r></w:p>`
	d, err := readDOCX(makeDOCX(t, body, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := renderDoc(d, map[string]any{"client_address_line_2": ""}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(d.parts[documentPart]), "<w:p>"); n != 2 {
		t.Errorf("%d paragraphs, want 2 (1.x keeps the empty one)", n)
	}
}

// MOD-TPL-13: list paragraphs keep their numbering properties whether a block drops or
// repeats them, so Word numbers what is left 1 to n with no gap; a template with a
// cross-reference gets the update-fields flag.
func TestMODTPL13NumberingAndFieldFlag(t *testing.T) {
	num := `<w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr>`
	p := func(text string) string { return `<w:p>` + num + `<w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	body := p("First.") + p("{% if answers.has_trust %}") + p("Trust.") + p("{% endif %}") +
		p("{% for c in answers.children %}") + p("Child {{ c }}.") + p("{% endfor %}") + p("Last.") +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF _Ref9 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>2</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	d, err := readDOCX(makeDOCX(t, body, nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.parts[settingsPart]; ok {
		t.Fatal("the blank DOCX already has settings")
	}
	vals := map[string]any{"answers": map[string]any{"has_trust": false, "children": []any{"Jordan", "Riley"}}}
	if err := renderDoc(d, vals); err != nil {
		t.Fatal(err)
	}
	x := string(d.parts[documentPart])
	if got := strings.Count(x, `<w:numId w:val="3"/>`); got != 4 {
		t.Errorf("%d numbered paragraphs, want 4 (First, two children, Last)", got)
	}
	for _, gone := range []string{"Trust.", "{%"} {
		if strings.Contains(x, gone) {
			t.Errorf("output still holds %q", gone)
		}
	}
	s, ok := d.parts[settingsPart]
	if !ok || !strings.Contains(string(s), `<w:updateFields w:val="true"/>`) {
		t.Fatalf("no update-fields flag: %s", s)
	}
	if !strings.Contains(string(d.parts["word/_rels/document.xml.rels"]), `Target="settings.xml"`) ||
		!strings.Contains(string(d.parts["[Content_Types].xml"]), `/word/settings.xml`) {
		t.Error("the new settings part has no relationship or content type")
	}
	b, err := d.bytes()
	if err != nil {
		t.Fatal(err)
	}
	wordValid(t, b)

	// Without a cross-reference nothing is added.
	d2, err := readDOCX(makeDOCX(t, p("{% if true %}")+p("Kept.")+p("{% endif %}"), nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := renderDoc(d2, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := d2.parts[settingsPart]; ok {
		t.Error("a template with no cross-reference got a settings part")
	}
}

// MOD-TPL-09: every problem is listed with its tag and paragraph, and rendering such a
// template stops with the same list.
func TestMODTPL09ProblemsNameTagAndParagraph(t *testing.T) {
	body := `<w:p><w:r><w:t>{% macro sig() %}Signed{% endmacro %}</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Dear {{ client.first_name }},</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>{% if answers.has_trust %}</w:t></w:r></w:p>`
	d, err := readDOCX(makeDOCX(t, body, nil))
	if err != nil {
		t.Fatal(err)
	}
	problems, err := d.syntaxProblems()
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 2 {
		t.Fatalf("%d problems, want 2: %v", len(problems), problems)
	}
	if problems[0].Tag != "macro" || !strings.Contains(problems[0].Paragraph, "{% macro sig() %}") {
		t.Errorf("first problem %+v doesn't name the macro and its paragraph", problems[0])
	}
	if !strings.Contains(problems[1].String(), `"{% if answers.has_trust %}"`) {
		t.Errorf("second problem %q doesn't name the unclosed if's paragraph", problems[1])
	}
	var se *syntaxError
	if err := renderDoc(d, map[string]any{}); !errors.As(err, &se) || len(se.Problems) == 0 {
		t.Fatalf("render: %v", err)
	}
	// The upload check refuses it with every problem.
	b, _ := d.bytes()
	err = checkSyntax(b, "template", "file")
	var ie *inputError
	if !errors.As(err, &ie) {
		t.Fatalf("checkSyntax: %v", err)
	}
	if ps, _ := ie.Extra["problems"].([]Problem); len(ps) != 2 {
		t.Errorf("refusal lists %v", ie.Extra["problems"])
	}
	if !strings.Contains(ie.Msg, "2 problems") {
		t.Errorf("refusal message %q", ie.Msg)
	}
}

// PRD 12.7: the template page lists every name and block with where each one is.
func TestTemplatePlaces(t *testing.T) {
	body := `<w:p><w:r><w:t>Dear {{ client.first_name }},</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>{% if answers.has_trust %}</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>The trust for {{ client.first_name }}.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>{% endif %}</w:t></w:r></w:p>`
	d, err := readDOCX(makeDOCX(t, body, map[string]string{"word/header1.xml": hdrPart(`<w:p><w:r><w:t>{{ matter.number }}</w:t></w:r></w:p>`)}))
	if err != nil {
		t.Fatal(err)
	}
	uses, blocks, err := d.places()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, u := range uses {
		got[u.Name] = strings.Join(u.Where, "; ")
	}
	if w := got["client.first_name"]; !strings.Contains(w, `"Dear {{ client.first_name }},"`) || !strings.Contains(w, `"The trust for`) {
		t.Errorf("client.first_name places: %q", w)
	}
	if w := got["matter.number"]; !strings.HasPrefix(w, "a header") {
		t.Errorf("matter.number places: %q", w)
	}
	if len(blocks) != 1 || blocks[0].Kind != "if" || !strings.Contains(blocks[0].Where, "{% if answers.has_trust %}") ||
		!strings.Contains(blocks[0].Ends, "{% endif %}") {
		t.Errorf("blocks: %+v", blocks)
	}
}

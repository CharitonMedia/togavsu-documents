package documents

import (
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-documents/internal/fakecore"
)

// End-to-end tests for the DOCX renderer through generation, Test with matter, the
// template page and the upload and save checks (PRD 12.4, 12.7). All text is synthetic.

// tableRow is one table row with one paragraph per cell.
func tableRow(cells ...string) string {
	var b strings.Builder
	b.WriteString("<w:tr>")
	for _, c := range cells {
		if c == "" {
			b.WriteString("<w:tc><w:p/></w:tc>")
			continue
		}
		b.WriteString("<w:tc>" + para(c) + "</w:tc>")
	}
	b.WriteString("</w:tr>")
	return b.String()
}

func table(rows ...string) string {
	return "<w:tbl><w:tblPr/>" + strings.Join(rows, "") + "</w:tbl>"
}

// conditionalBody is a letter with a block spanning three paragraphs and a table, a for
// block over the children with "and" before the last, and a for control row.
func conditionalBody() string {
	return para("Dear {{ client.first_name }},") +
		para("{% if answers.has_trust %}") +
		para("Trust paragraph one.") + para("Trust paragraph two.") +
		table(tableRow("Trustee", "{{ client.full_name }}")) +
		para("Trust paragraph three.") +
		para("{% endif %}") +
		para("{% for child in parties_by_role.child %}") +
		para("{% if loop.last and loop.length > 1 %}and {% endif %}{{ child.full_name }}") +
		para("{% endfor %}") +
		table(tableRow("Party", "Role"), tableRow("{% for p in parties %}", ""), tableRow("{{ p.full_name }}", "{{ p.role_label }}"), tableRow("{% endfor %}", "")) +
		para("") +
		para("{{ client.middle_name|default('') }}") +
		para("Closing.")
}

// MOD-TPL-03, 04, 05, 07 and 12 through the module: Test with matter previews the
// conditional letter both ways and files nothing; Generate files the same text.
func TestPGConditionalTemplateGenerates(t *testing.T) {
	e := newEnv(t)
	e.valuesWorld()
	e.avery.MiddleName = ""
	kid := e.core.AddContact(fakecore.Contact{FullName: "Riley Sample", GivenName: "Riley", FamilyName: "Sample", DateOfBirth: "2018-07-09"})
	e.core.AddParty(fakecore.Party{MatterID: e.matter.ID, ContactID: kid.ID, Role: "child"})
	tok := e.tok(e.attorney)
	tm := e.uploadTemplate(tok, "Trust letter", makeDOCX(t, conditionalBody(), nil), nil)
	e.want(e.do(http.MethodPost, "/api/templates/"+tm.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "has_trust", "type": "yes_no", "label": "Is there a trust?"}}}), http.StatusOK)

	files, events := len(e.core.Files), len(e.core.EventsCopy())
	runs := e.count(`SELECT count(*) FROM generation_runs`)
	preview := func(trust string) string {
		t.Helper()
		r := e.do(http.MethodPost, "/api/templates/"+tm.ID+"/test", tok, map[string]any{"matter_id": e.matter.ID, "answers": map[string]any{"has_trust": trust}})
		e.want(r, http.StatusOK)
		return docText(t, r.Body, documentPart)
	}
	with, without := preview("yes"), preview("no")
	for _, w := range []string{"Trust paragraph one.", "Trust paragraph two.", "Trustee", "Trust paragraph three."} {
		if !strings.Contains(with, w) {
			t.Fatalf("MOD-TPL-03: %q missing when true:\n%s", w, with)
		}
		if strings.Contains(without, w) {
			t.Fatalf("MOD-TPL-03: %q present when false:\n%s", w, without)
		}
	}
	if strings.Contains(with+without, "{%") || strings.Contains(with+without, "{{") {
		t.Fatal("a tag reached the output")
	}
	// MOD-TPL-04: one paragraph per child, in the order the core lists them, "and"
	// before the last.
	var ps []*fakecore.Party
	for _, p := range e.core.Parties {
		if p.MatterID == e.matter.ID && p.Role == "child" {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].ID < ps[j].ID }) // the core's order
	var kids []string
	for _, p := range ps {
		kids = append(kids, e.core.Contacts[p.ContactID].FullName)
	}
	paras := strings.Split(strings.TrimRight(without, "\n"), "\n")
	wantParas := []string{"Dear Avery,", kids[0], "and " + kids[1]}
	for i, w := range wantParas {
		if paras[i] != w {
			t.Fatalf("MOD-TPL-04 paragraph %d is %q, want %q:\n%s", i, paras[i], w, without)
		}
	}
	// MOD-TPL-07: the control paragraphs and the empty-expression paragraph went; the
	// paragraph that was empty in the template stayed, before Closing.
	if paras[len(paras)-1] != "Closing." || paras[len(paras)-2] != "" {
		t.Fatalf("MOD-TPL-07 ending:\n%q", paras)
	}
	// MOD-TPL-05: one row per party, control rows gone.
	for _, w := range []string{"Avery Sample", "Casey Example", "Jordan Sample", "Riley Sample"} {
		if !strings.Contains(without, w) {
			t.Fatalf("MOD-TPL-05: no row for %s", w)
		}
	}
	if len(e.core.Files) != files || len(e.core.EventsCopy()) != events || e.count(`SELECT count(*) FROM generation_runs`) != runs {
		t.Fatal("MOD-TPL-12: Test with matter filed or recorded something")
	}

	r := e.generate(tok, e.matter.ID, map[string]any{"template_id": tm.ID, "answers": map[string]any{"has_trust": "yes"}})
	e.want(r, http.StatusCreated)
	var run Run
	r.json(t, &run)
	if got := e.fileText(run.FileIDs[0]); !strings.Contains(got, "Trust paragraph two.") || strings.Contains(got, "{%") {
		t.Fatalf("generated text:\n%s", got)
	}
}

// MOD-TPL-08: an undefined name stops Generate naming the template, the name and the
// paragraph, and publishes nothing; default() on the same name renders the fallback.
func TestPGMODTPL08UndefinedStops(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "Nickname letter", makeDOCX(t, para("{% if true %}")+para("Hello {{ client.nickname }} and family.")+para("{% endif %}"), nil), nil)
	files, events := len(e.core.Files), len(e.core.EventsCopy())
	r := e.generate(tok, e.matter.ID, map[string]any{"template_id": tm.ID})
	e.want(r, http.StatusUnprocessableEntity)
	var body struct {
		Missing []Missing `json:"missing"`
	}
	r.json(t, &body)
	if len(body.Missing) != 1 || body.Missing[0].TemplateName != "Nickname letter" || body.Missing[0].Token != "client.nickname" ||
		!strings.Contains(body.Missing[0].Reason, `"Hello {{ client.nickname }} and family."`) {
		t.Fatalf("refusal: %s", r.Body)
	}
	if len(e.core.Files) != files || len(e.core.EventsCopy()) != events {
		t.Fatal("a stopped run published a file or wrote an event")
	}
	// The assemble page form shows the same as a plain page.
	pg := e.page("/matter/new?matter_id="+e.matter.ID+"&template_id="+tm.ID, tok)
	e.want(pg, http.StatusOK)
	f := formTo(t, pg.str(), "/api/matters/"+e.matter.ID+"/generate")
	res := e.submit(f)
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.str(), "Nickname letter") || !strings.Contains(res.str(), "client.nickname") ||
		!strings.Contains(res.str(), "<h1>That didn't work</h1>") {
		t.Fatalf("browser refusal: %d %s", res.Status, res.Body)
	}
	if len(e.core.Files) != files {
		t.Fatal("the browser run published a file")
	}

	fallback := e.uploadTemplate(tok, "Nickname fallback", makeDOCX(t, para("Hello {{ client.nickname|default('friend') }}."), nil), nil)
	r = e.generate(tok, e.matter.ID, map[string]any{"template_id": fallback.ID})
	e.want(r, http.StatusCreated)
	var run Run
	r.json(t, &run)
	if got := strings.TrimSpace(e.fileText(run.FileIDs[0])); got != "Hello friend." {
		t.Fatalf("fallback %q", got)
	}
}

// macroBody is a template whose second paragraph defines a macro and whose third
// opens an if it never closes.
func macroBody() string {
	return para("Dear {{ client.first_name }},") + para("{% macro sig(name) %}{{ name }}{% endmacro %}") + para("{% if answers.has_trust %}") + para("Closing.")
}

// MOD-TPL-09: upload by API and by the browser form is refused naming the macro and its
// paragraph, with every problem listed, and nothing is published.
func TestPGMODTPL09MacroRefused(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	files := len(e.core.Files)
	r := e.do(http.MethodPost, "/api/templates", tok, multipartForm(map[string]string{"mode": "upload", "name": "Macro letter"}, "macro-letter.docx", makeDOCX(t, macroBody(), nil)))
	e.want(r, http.StatusUnprocessableEntity)
	var body struct {
		Message  string    `json:"message"`
		Problems []Problem `json:"problems"`
	}
	r.json(t, &body)
	if len(body.Problems) != 2 || body.Problems[0].Tag != "macro" || !strings.Contains(body.Problems[0].Paragraph, "{% macro sig(name) %}") ||
		!strings.Contains(body.Problems[1].Paragraph, "{% if answers.has_trust %}") || !strings.Contains(body.Message, "2 problems") {
		t.Fatalf("refusal: %s", r.Body)
	}
	if len(e.core.Files) != files || e.count(`SELECT count(*) FROM templates`) != 0 {
		t.Fatal("a refused upload published a file or saved a template")
	}

	// The New template form on the Templates tab, with the file attached.
	pg := e.page("/templates/new", tok)
	e.want(pg, http.StatusOK)
	f := formTo(t, pg.str(), "/api/templates")
	fields := map[string]string{}
	for k := range f.Fields {
		fields[k] = f.Fields.Get(k)
	}
	fields["name"] = "Macro letter"
	fields["mode"] = "upload"
	res := e.do(http.MethodPost, f.submitPath(), "", multipartForm(fields, "macro-letter.docx", makeDOCX(t, macroBody(), nil)))
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.str(), "<h1>That didn't work</h1>") ||
		!strings.Contains(res.str(), "{% macro %} isn&#39;t supported") || !strings.Contains(res.str(), "in the paragraph starting &#34;{% macro sig(name) %}") {
		t.Fatalf("browser refusal: %d %s", res.Status, res.Body)
	}
	if len(e.core.Files) != files {
		t.Fatal("the browser upload published a file")
	}

	// A component with a macro is refused the same way.
	r = e.do(http.MethodPost, "/api/components", tok, multipartForm(map[string]string{"mode": "upload", "name": "Bad caption", "category": "caption"}, "bad.docx", makeDOCX(t, para("{% macro x() %}{% endmacro %}"), nil)))
	if r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.str(), "component can't be saved") {
		t.Fatalf("component: %d %s", r.Status, r.Body)
	}
}

// PRD 12.7: saving a template whose body was edited to hold a bad tag is refused with
// the problems listed; the template page lists names and blocks with where each is.
func TestPGTemplateSaveCheckAndPage(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "Checked letter", makeDOCX(t, para("Dear {{ client.first_name }},")+para("{% if answers.has_trust %}")+para("Trust text.")+para("{% endif %}"), nil), nil)

	pg := e.page("/templates/"+tm.ID, tok)
	e.want(pg, http.StatusOK)
	for _, w := range []string{"Where each name is used", "<code>client.first_name</code>: the body, paragraph starting &#34;Dear {{ client.first_name }},&#34;",
		"<code>{% if answers.has_trust %}</code>: the body", "ends in the body, paragraph starting &#34;{% endif %}&#34;"} {
		if !strings.Contains(pg.str(), w) {
			t.Fatalf("template page lacks %q:\n%s", w, pg.Body)
		}
	}
	chk := e.do(http.MethodGet, "/api/templates/"+tm.ID+"/check", tok, nil)
	e.want(chk, http.StatusOK)
	var rep CheckReport
	chk.json(t, &rep)
	if len(rep.Blocks) != 1 || rep.Blocks[0].Kind != "if" || len(rep.Problems) != 0 {
		t.Fatalf("check: %s", chk.Body)
	}

	// The body is edited in the editor to hold a macro; saving the metadata is refused.
	e.core.AddVersion(tm.BodyFileID, makeDOCX(t, macroBody(), nil), e.staff.ID, "editor")
	r := e.do(http.MethodPatch, "/api/templates/"+tm.ID, tok, map[string]any{"name": "Renamed"})
	if r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.str(), "macro") {
		t.Fatalf("save: %d %s", r.Status, r.Body)
	}
	if e.count(`SELECT count(*) FROM templates WHERE name = 'Renamed'`) != 0 {
		t.Fatal("the refused save changed the template")
	}
	chk = e.do(http.MethodGet, "/api/templates/"+tm.ID+"/check", tok, nil)
	chk.json(t, &rep)
	if len(rep.Problems) != 2 || !strings.Contains(rep.Problems[0], "{% macro %}") {
		t.Fatalf("check lists %v", rep.Problems)
	}
	// Generate stops with the same problems and publishes nothing.
	files := len(e.core.Files)
	g := e.generate(tok, e.matter.ID, map[string]any{"template_id": tm.ID})
	if g.Status != http.StatusUnprocessableEntity || !strings.Contains(g.str(), "macro") || len(e.core.Files) != files {
		t.Fatalf("generate: %d %s", g.Status, g.Body)
	}
}

// Walls: a user outside a walled matter can't preview or generate a conditional
// template on it, and nothing of the matter shows.
func TestPGConditionalTemplateWalls(t *testing.T) {
	e := newEnv(t)
	att, staff := e.tok(e.attorney), e.tok(e.staff)
	walled := e.core.AddMatter(fakecore.Matter{Number: "2026-0003", Name: "Hidden v. Placeholder", PracticeAreaID: e.family, Wall: []string{e.attorney.ID}})
	e.core.AddParty(fakecore.Party{MatterID: walled.ID, ContactID: e.avery.ID, Role: "client", Primary: true})
	tm := e.uploadTemplate(att, "Walled letter", makeDOCX(t, para("{% if true %}")+para("{{ matter.name }}")+para("{% endif %}"), nil), nil)
	for _, c := range []resp{
		e.generate(staff, walled.ID, map[string]any{"template_id": tm.ID}),
		e.do(http.MethodPost, "/api/templates/"+tm.ID+"/test", staff, map[string]any{"matter_id": walled.ID}),
	} {
		if c.Status != http.StatusNotFound || strings.Contains(c.str(), "Hidden v. Placeholder") {
			t.Fatalf("outside the wall: %d %s", c.Status, c.Body)
		}
	}
	pr := e.do(http.MethodPost, "/api/templates/"+tm.ID+"/test", att, map[string]any{"matter_id": walled.ID})
	if pr.Status != http.StatusOK || strings.TrimSpace(docText(t, pr.Body, documentPart)) != "Hidden v. Placeholder" {
		t.Fatalf("inside the wall: %d", pr.Status)
	}
}

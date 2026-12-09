package documents

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-documents/internal/fakecore"
)

// Synthetic contact details for the value tests. The identifier is a made-up number in
// the shape of an SSN, the attorney-only field.
const (
	testSSN   = "900-55-0001"
	testEmail = "avery.sample@example.test"
)

func (e *env) valuesWorld() {
	c := e.core
	e.avery.DateOfBirth = "1990-04-05"
	e.avery.MiddleName = "Q"
	e.avery.Identifier = testSSN
	e.avery.CustomFields = append(e.avery.CustomFields, fakecore.CustomValue{Key: "pronouns", Value: "they/them"})
	c.AddEmail(fakecore.Email{ContactID: e.avery.ID, Email: "old@example.test", EffectiveTo: strPtr("2020-01-01")})
	c.AddEmail(fakecore.Email{ContactID: e.avery.ID, Email: testEmail, Primary: true})
	c.AddPhone(fakecore.Phone{ContactID: e.avery.ID, E164: "+15550100", Primary: true})
	e.matter.OpenedOn = strPtr("2026-01-15")
	c.CFDefs = append(c.CFDefs, fakecore.CFDef{ID: c.ID(), RecordType: "matter", Key: "fee", Label: "Fee", FieldType: "money"})
	e.matter.CustomFields = append(e.matter.CustomFields, fakecore.CustomValue{Key: "fee", Value: "1500.00"})
	c.PartyRoles["child"] = "Child"
	kid := c.AddContact(fakecore.Contact{FullName: "Jordan Sample", GivenName: "Jordan", FamilyName: "Sample", DateOfBirth: "2015-03-01"})
	c.AddParty(fakecore.Party{MatterID: e.matter.ID, ContactID: kid.ID, Role: "child"})
}

func strPtr(s string) *string { return &s }

// PRD 12.5: the record objects beside the 1.x tokens, as the viewer reads them.
func TestPGValuesObjects(t *testing.T) {
	e := newEnv(t)
	e.valuesWorld()
	tok := e.tok(e.attorney)
	body := para("{{ matter.number }}|{{ matter.name }}|{{ matter.county }}|{{ matter.practice_area }}|{{ matter.opened_on }}|{{ matter.custom.judge }}|{{ matter.custom.hearing }}|{{ matter.custom.fee }}") +
		para("{{ client.full_name }}|{{ client.middle_name }}|{{ client.address_line_1 }}|{{ client.city }}|{{ client.zip }}|{{ client.email }}|{{ client.phone }}|{{ client.birth_date }}|{{ client.pronouns }}|{{ client.custom.employer }}|{{ client.also_known_as[0] }}") +
		para("{{ parties_by_role.child[0].full_name }}|{{ parties_by_role.child[0].role_label }}|{{ parties_by_role.opposing_party[0].full_name }}|{{ parties[0].role }}") +
		para("{{ firm.name }}|{{ firm.short_name }}|{{ attorney.name }}|{{ today }}|{{ client_full_name }}|{{ matter_number }}") +
		para("{% for p in parties %}") + para("{{ loop.index }} {{ p.full_name }} ({{ p.role_label }})") + para("{% endfor %}") +
		para("Served: {{ served_party.full_name }} at {{ served_party.address }}")
	tm := e.uploadTemplate(tok, "Values letter", makeDOCX(t, body, nil), nil)
	r := e.generate(tok, e.matter.ID, map[string]any{"template_id": tm.ID, "served_party_id": e.oppParty.ID})
	e.want(r, http.StatusCreated)
	var run Run
	r.json(t, &run)
	got := strings.TrimSpace(e.fileText(run.FileIDs[0]))
	want := []string{
		"2026-0001|Sample v. Example|Testcounty|Family law|2026-01-15|Hon. Test|2026-12-01|1500.0",
		"Avery Sample|Q|1 Test Way|Testville|75001|" + testEmail + "|+15550100|1990-04-05|they/them|Testco|A. Sample",
		"Jordan Sample|Child|Casey Example|",
		"Sample Law PLLC|Sample Law|Jordan Q. Testlawyer|2026-11-12|Avery Sample|2026-0001",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
	if !strings.Contains(got, "Served: Casey Example at 5 Other St, Testville, TX 75002") || strings.Count(got, "(Child)") != 1 ||
		strings.Count(got, "(Client)") != 1 || strings.Count(got, "(Respondent)") != 1 {
		t.Fatalf("parties or served party:\n%s", got)
	}
	// The record values were read for the run and kept nowhere.
	e.assertNowhere(testEmail)
	e.assertNowhere(testSSN)
}

// MOD-TPL-11: a contact field the viewer can't read under the attorney-only rule is
// undefined, and generation stops naming it, publishing nothing. The attorney who may
// read it generates. The number appears in no table, log, event or refusal.
func TestPGMODTPL11AttorneyOnlyFieldUndefined(t *testing.T) {
	e := newEnv(t)
	e.valuesWorld()
	att, staff := e.tok(e.attorney), e.tok(e.staff)
	tm := e.uploadTemplate(att, "Identity affidavit", makeDOCX(t, para("Affiant {{ client.full_name }}, number {{ client.identifier }}."), nil), nil)

	files, events := len(e.core.Files), len(e.core.EventsCopy())
	r := e.generate(staff, e.matter.ID, map[string]any{"template_id": tm.ID})
	e.want(r, http.StatusUnprocessableEntity)
	var body struct {
		Message string    `json:"message"`
		Missing []Missing `json:"missing"`
	}
	r.json(t, &body)
	if len(body.Missing) != 1 || body.Missing[0].Token != "client.identifier" || body.Missing[0].TemplateName != "Identity affidavit" ||
		!strings.Contains(body.Missing[0].Reason, `"Affiant {{ client.full_name }}, number`) {
		t.Fatalf("refusal: %s", r.Body)
	}
	if len(e.core.Files) != files || len(e.core.EventsCopy()) != events {
		t.Fatal("a stopped run published a file or wrote an event")
	}
	if n := e.count(`SELECT count(*) FROM generation_runs WHERE outcome = 'failed' AND error_report::text LIKE '%client.identifier%'`); n != 1 {
		t.Fatalf("%d failed runs name the field", n)
	}
	// The same field is undefined on Test with matter for staff.
	pr := e.do(http.MethodPost, "/api/templates/"+tm.ID+"/test", staff, map[string]any{"matter_id": e.matter.ID})
	if pr.Status != http.StatusUnprocessableEntity || !strings.Contains(pr.str(), "client.identifier") {
		t.Fatalf("preview: %d %s", pr.Status, pr.Body)
	}

	// The attorney may read it.
	r = e.generate(att, e.matter.ID, map[string]any{"template_id": tm.ID})
	e.want(r, http.StatusCreated)
	var run Run
	r.json(t, &run)
	if !strings.Contains(e.fileText(run.FileIDs[0]), "number "+testSSN+".") {
		t.Fatal("the attorney's draft lacks the field")
	}
	// The no-secrets check: the number is only in the attorney's own draft file.
	e.assertNowhere(testSSN)
	if strings.Contains(r.str(), testSSN) || strings.Contains(pr.str(), testSSN) {
		t.Fatal("a response holds the number")
	}
}

// Walls: a contact the core hides is left out of its party, and a template using its
// name stops naming it; a user outside a walled matter gets the module's 404 on the
// assemble page, Generate, the test page and the preview.
func TestPGValuesWalls(t *testing.T) {
	e := newEnv(t)
	e.valuesWorld()
	att, staff := e.tok(e.attorney), e.tok(e.staff)
	hidden := e.core.AddContact(fakecore.Contact{FullName: "Walled Placeholder", GivenName: "Walled", Hidden: true})
	e.core.PartyRoles["witness"] = "Witness"
	e.core.AddParty(fakecore.Party{MatterID: e.matter.ID, ContactID: hidden.ID, Role: "witness"})
	tm := e.uploadTemplate(att, "Witness list", makeDOCX(t, para("{{ parties_by_role.witness[0].role_label }}: {{ parties_by_role.witness[0].full_name }}"), nil), nil)
	r := e.generate(att, e.matter.ID, map[string]any{"template_id": tm.ID})
	if r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.str(), "parties_by_role.witness[0].full_name") || strings.Contains(r.str(), "Walled Placeholder") {
		t.Fatalf("hidden contact: %d %s", r.Status, r.Body)
	}

	walled := e.core.AddMatter(fakecore.Matter{Number: "2026-0002", Name: "Walled v. Placeholder", PracticeAreaID: e.family, Wall: []string{e.attorney.ID}})
	e.core.AddParty(fakecore.Party{MatterID: walled.ID, ContactID: e.avery.ID, Role: "client", Primary: true})
	plain := e.uploadTemplate(att, "Plain", makeDOCX(t, para("{{ matter.name }} {{ client.full_name }}"), nil), nil)
	for _, c := range []resp{
		e.page("/matter/new?matter_id="+walled.ID+"&template_id="+plain.ID, staff),
		e.generate(staff, walled.ID, map[string]any{"template_id": plain.ID}),
		e.page("/templates/"+plain.ID+"/test?matter_id="+walled.ID, staff),
		e.do(http.MethodPost, "/api/templates/"+plain.ID+"/test", staff, map[string]any{"matter_id": walled.ID}),
	} {
		if c.Status != http.StatusNotFound || strings.Contains(c.str(), "Walled v. Placeholder") {
			t.Fatalf("outside the wall: %d %s", c.Status, c.Body)
		}
	}
	if pg := e.page("/templates/"+plain.ID+"/test", staff); strings.Contains(pg.str(), "Walled v. Placeholder") {
		t.Fatal("the test page lists a walled matter")
	}
	// Inside the wall it works.
	pr := e.do(http.MethodPost, "/api/templates/"+plain.ID+"/test", att, map[string]any{"matter_id": walled.ID})
	if pr.Status != http.StatusOK || !strings.Contains(docText(t, pr.Body, documentPart), "Walled v. Placeholder Avery Sample") {
		t.Fatalf("inside the wall: %d", pr.Status)
	}
}

// MOD-TPL-10 in the browser: questions saved from the template page's form, a repeating
// group "children" answered on the assemble page's form, one paragraph per entry, and
// the typed names in no table, log or event.
func TestPGMODTPL10QuestionsInBrowser(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "Children notice", makeDOCX(t, para("Re: {{ matter_name }} at {{ school_name }}")+
		para("{% for child in answers.children %}")+para("Child {{ loop.index }}: {{ child.name }}, born {{ child.born }}")+para("{% endfor %}")+
		para("Fee: {{ answers.fee }}. Agreed: {{ answers.agree }}."), nil), nil)

	// The template page's questions editor.
	pg := e.page("/templates/"+tm.ID, tok)
	e.want(pg, http.StatusOK)
	if !strings.Contains(pg.str(), "Test with matter") || !strings.Contains(pg.str(), "<code>answers.children</code>") {
		t.Fatal("the template page lacks the test link, or the unasked answers.children as a typed name")
	}
	f := formTo(t, pg.str(), "/api/templates/"+tm.ID+"/questions")
	set := func(i, part, v string) { f.Fields.Set("q."+i+"."+part, v) }
	set("0", "name", "children")
	set("0", "type", "group")
	set("0", "label", "Children")
	set("0", "required", "true")
	set("1", "name", "name")
	set("1", "label", "Child's full name")
	set("1", "group", "children")
	set("2", "name", "born")
	set("2", "type", "date")
	set("2", "label", "Date of birth")
	set("2", "group", "children")
	r := e.submit(f)
	pg = e.follow(r)
	e.want(pg, http.StatusOK)
	// The page now lists the rows saved; add two more questions with its blank rows.
	f = formTo(t, pg.str(), "/api/templates/"+tm.ID+"/questions")
	if f.Fields.Get("q.0.name") != "children" || f.Fields.Get("q.1.group") != "children" || f.Fields.Get("q.0.type") != "group" {
		t.Fatalf("saved rows: %v", f.Fields)
	}
	f.Fields.Set("q.3.name", "fee")
	f.Fields.Set("q.3.type", "money")
	f.Fields.Set("q.3.label", "Flat fee")
	f.Fields.Set("q.4.name", "agree")
	f.Fields.Set("q.4.type", "yes_no")
	f.Fields.Set("q.4.label", "Client agrees")
	pg = e.follow(e.submit(f))
	if !strings.Contains(pg.str(), "<code>answers.children</code>") || !strings.Contains(pg.str(), "<code>school_name</code>") {
		t.Fatalf("check lists: %s", pg.Body)
	}

	// The assemble page: token inputs, then the questions.
	pg = e.page("/matter/new?matter_id="+e.matter.ID+"&template_id="+tm.ID, tok)
	e.want(pg, http.StatusOK)
	s := pg.str()
	if i, j := strings.Index(s, `name="values.school_name"`), strings.Index(s, `data-field="children"`); i < 0 || j < 0 || i > j {
		t.Fatal("the questions don't follow the token inputs")
	}
	if !strings.Contains(s, "/static/forms.js") {
		t.Fatal("no Add script for the repeating group")
	}
	if js := e.do(http.MethodGet, "/static/forms.js", "", nil); js.Status != 200 || !strings.Contains(js.Header.Get("Content-Type"), "javascript") {
		t.Fatal("forms.js isn't served")
	}
	gen := formTo(t, s, "/api/matters/"+e.matter.ID+"/generate")
	for _, req := range gen.Required {
		if gen.Fields.Get(req) == "" && req != "values.school_name" {
			t.Fatalf("unexpected required input %s", req)
		}
	}
	const kid1, kid2 = "Jordan Unlisted Sample", "Riley Unlisted Sample"
	gen.Fields.Set("values.school_name", "Testcounty Elementary")
	n := gen.addRow(t, "children")
	gen.Fields.Set("children["+itoa(n)+"].name", kid1)
	gen.Fields.Set("children["+itoa(n)+"].born", "2015-03-01")
	n = gen.addRow(t, "children")
	gen.Fields.Set("children["+itoa(n)+"].name", kid2)
	gen.Fields.Set("children["+itoa(n)+"].born", "2018-07-09")
	gen.Fields.Set("fee", "1250.50")
	gen.Fields["agree"] = append(gen.Fields["agree"], "true") // the box ticked after its hidden false
	res := e.follow(e.submit(gen))
	e.want(res, http.StatusOK)
	runs := e.do(http.MethodGet, "/api/matters/"+e.matter.ID+"/runs", tok, nil)
	var list struct {
		Data []Run `json:"data"`
	}
	runs.json(t, &list)
	if len(list.Data) == 0 || list.Data[0].Outcome != "succeeded" {
		t.Fatalf("runs: %s", runs.Body)
	}
	got := strings.TrimSpace(e.fileText(list.Data[0].FileIDs[0]))
	want := "Re: Sample v. Example at Testcounty Elementary\nChild 1: " + kid1 + ", born 2015-03-01\nChild 2: " + kid2 +
		", born 2018-07-09\nFee: 1250.5. Agreed: True."
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	e.assertNowhere(kid1)
	e.assertNowhere(kid2)
	e.assertNowhere("1250.5")

	// A required group with no entries is refused, naming the question only.
	r = e.generate(tok, e.matter.ID, map[string]any{"template_id": tm.ID, "values": map[string]string{"school_name": "X"}, "answers": map[string]any{"children": []any{}}})
	if r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.str(), "answers.children") {
		t.Fatalf("empty required group: %d %s", r.Status, r.Body)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// The questions endpoints: JSON in and out, problems listed in plain words, package
// questions asked first and once.
func TestPGQuestionsAPI(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	a := e.uploadTemplate(tok, "First", makeDOCX(t, para("{{ answers.court }} {{ answers.note }}"), nil), nil)
	b := e.uploadTemplate(tok, "Second", makeDOCX(t, para("{{ answers.court }} {{ answers.extra }}"), nil), nil)

	r := e.do(http.MethodPost, "/api/templates/"+a.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "court", "type": "choice", "label": "Court", "options": []string{"District", "County"}, "required": true},
		{"name": "note", "type": "long_text", "label": "Note"},
	}})
	e.want(r, http.StatusOK)
	r = e.do(http.MethodPost, "/api/templates/"+b.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "court", "type": "text", "label": "Court (second)"}, {"name": "extra", "type": "number", "label": "Extra"},
	}})
	e.want(r, http.StatusOK)
	bad := e.do(http.MethodPost, "/api/templates/"+a.ID+"/questions", tok, map[string]any{"questions": []map[string]any{{"name": "Bad Name", "label": ""}}})
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "lower-case letters") {
		t.Fatalf("bad: %d %s", bad.Status, bad.Body)
	}
	// A bad save from the page shows the problems as a page.
	page := e.do(http.MethodPost, "/api/templates/"+a.ID+"/questions", "", url.Values{"context": {tok}, "_return": {"/templates/" + a.ID},
		"q.0.name": {"pick"}, "q.0.type": {"choice"}, "q.0.label": {"Pick"}})
	if page.Status != http.StatusUnprocessableEntity || !strings.Contains(page.str(), "<li>The question pick is a choice and needs at least one option.</li>") {
		t.Fatalf("bad page: %d %s", page.Status, page.Body)
	}
	if e.do(http.MethodGet, "/api/templates/nope/questions", tok, nil).Status != http.StatusNotFound {
		t.Fatal("unknown template")
	}

	pr := e.do(http.MethodPost, "/api/packages", tok, map[string]any{"name": "Both", "template_ids": []string{a.ID, b.ID}})
	e.want(pr, http.StatusCreated)
	var p Package
	pr.json(t, &p)
	e.want(e.do(http.MethodPost, "/api/packages/"+p.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "note", "type": "text", "label": "Package note"},
	}}), http.StatusOK)
	if pg := e.page("/packages/"+p.ID, tok); !strings.Contains(pg.str(), `value="note"`) {
		t.Fatal("the package page doesn't list its question")
	}
	as := e.do(http.MethodGet, "/api/matters/"+e.matter.ID+"/assemble?package_id="+p.ID, tok, nil)
	var asm Assembly
	as.json(t, &asm)
	var names []string
	for _, q := range asm.Questions {
		names = append(names, q.Name+":"+q.Label)
	}
	if strings.Join(names, ",") != "note:Package note,court:Court,extra:Extra" {
		t.Fatalf("run questions %v", names)
	}
	run := e.generate(tok, e.matter.ID, map[string]any{"package_id": p.ID, "answers": map[string]any{"court": "County", "note": "n", "extra": "4"}})
	e.want(run, http.StatusCreated)
	var rr Run
	run.json(t, &rr)
	if got := e.fileText(rr.FileIDs[1]); !strings.Contains(got, "County 4") {
		t.Fatalf("second: %q", got)
	}
	bad = e.generate(tok, e.matter.ID, map[string]any{"package_id": p.ID, "answers": map[string]any{"court": "Supreme"}})
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "First: answers.court (the answer is not one of the choices)") ||
		strings.Contains(bad.str(), "Supreme") {
		t.Fatalf("bad answer: %s", bad.Body)
	}
	e.assertNowhere("Supreme")
}

// MOD-TPL-12: Test with matter, in the browser: pick a matter, fill the form, get a
// preview DOCX; no file, upload, run or event is made.
func TestPGMODTPL12TestWithMatter(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "Preview letter", makeDOCX(t, para("{{ client.full_name }} re {{ school_name }}: {{ answers.topic }}"), nil), nil)
	e.want(e.do(http.MethodPost, "/api/templates/"+tm.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "topic", "type": "text", "label": "Topic", "required": true}}}), http.StatusOK)

	files, events, bulks := len(e.core.Files), len(e.core.EventsCopy()), e.core.BulkCalls
	uploads := e.core.Requests["POST /api/v1/file-uploads"]
	runs := e.count(`SELECT count(*) FROM generation_runs`)

	pg := e.page("/templates/"+tm.ID+"/test", tok)
	e.want(pg, http.StatusOK)
	if !strings.Contains(pg.str(), "2026-0001 Sample v. Example") {
		t.Fatalf("matter list: %s", pg.Body)
	}
	pick := formTo(t, pg.str(), "/templates/"+tm.ID+"/test")
	pick.Fields.Set("q", "Sample")
	found := e.submit(pick)
	e.want(found, http.StatusOK)
	link := linkTo(t, found.str(), "matter_id="+e.matter.ID)
	pg = e.do(http.MethodGet, link, "", nil)
	e.want(pg, http.StatusOK)
	f := formTo(t, pg.str(), "/api/templates/"+tm.ID+"/test")
	if f.Fields.Get("matter_id") != e.matter.ID {
		t.Fatal("the form lacks the matter")
	}
	f.Fields.Set("values.school_name", "Testcounty Elementary")
	f.Fields.Set("topic", "Enrollment")
	res := e.submit(f)
	if res.Status != http.StatusOK || res.Header.Get("Content-Type") != docxMedia ||
		res.Header.Get("Content-Disposition") != `attachment; filename="preview-letter-preview.docx"` {
		t.Fatalf("preview: %d %v", res.Status, res.Header)
	}
	if got := strings.TrimSpace(docText(t, res.Body, documentPart)); got != "Avery Sample re Testcounty Elementary: Enrollment" {
		t.Fatalf("preview text %q", got)
	}
	if len(e.core.Files) != files || len(e.core.EventsCopy()) != events || e.core.BulkCalls != bulks ||
		e.core.Requests["POST /api/v1/file-uploads"] != uploads || e.count(`SELECT count(*) FROM generation_runs`) != runs {
		t.Fatal("Test with matter filed or recorded something")
	}
	e.assertNowhere("Enrollment")

	// A missing answer is a plain page naming it, and still records nothing.
	f.Fields.Del("topic")
	bad := e.submit(f)
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "answers.topic") || !strings.Contains(bad.str(), "<h1>That didn't work</h1>") {
		t.Fatalf("missing answer: %d %s", bad.Status, bad.Body)
	}
	if e.count(`SELECT count(*) FROM generation_runs`) != runs {
		t.Fatal("a refused preview recorded a run")
	}
}

var regexpHref = regexp.MustCompile(`href="([^"]*)"`)

// linkTo finds the one link on a page whose address holds part, as a test path.
func linkTo(t *testing.T, page, part string) string {
	t.Helper()
	var out []string
	for _, m := range regexpHref.FindAllStringSubmatch(page, -1) {
		h := strings.ReplaceAll(m[1], "&amp;", "&")
		if strings.Contains(h, part) {
			out = append(out, strings.TrimPrefix(h, Prefix))
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d links hold %s", len(out), part)
	}
	return out[0]
}

// Every new endpoint is in the module's OpenAPI document.
func TestPGOpenAPIListsValueEndpoints(t *testing.T) {
	e := newEnv(t)
	r := e.do(http.MethodGet, "/api/openapi.json", e.tok(e.staff), nil)
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.NewDecoder(bytes.NewReader(r.Body)).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	for path, methods := range map[string][]string{
		Prefix + "/api/templates/{id}/questions": {"get", "post"},
		Prefix + "/api/packages/{id}/questions":  {"get", "post"},
		Prefix + "/api/templates/{id}/test":      {"post"},
	} {
		for _, m := range methods {
			if _, ok := doc.Paths[path][m]; !ok {
				t.Errorf("OpenAPI lacks %s %s", m, path)
			}
		}
	}
}

// The Test with matter page's search narrows the list itself: the core's matter list
// takes no search text, and the fake ignores q the same way.
func TestPGTestWithMatterSearch(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	e.core.AddMatter(fakecore.Matter{Number: "2026-0009", Name: "Other v. Unrelated", PracticeAreaID: e.family})
	tm := e.uploadTemplate(tok, "Search letter", makeDOCX(t, para("{{ matter.name }}"), nil), nil)
	all := e.page("/templates/"+tm.ID+"/test", tok)
	e.want(all, http.StatusOK)
	if !strings.Contains(all.str(), "Other v. Unrelated") || !strings.Contains(all.str(), "Sample v. Example") {
		t.Fatalf("a blank search lists every matter: %s", all.Body)
	}
	pick := formTo(t, all.str(), "/templates/"+tm.ID+"/test")
	pick.Fields.Set("q", "sample EXAMPLE")
	found := e.submit(pick)
	e.want(found, http.StatusOK)
	if !strings.Contains(found.str(), "Sample v. Example") || strings.Contains(found.str(), "Other v. Unrelated") {
		t.Fatalf("search for Sample: %s", found.Body)
	}
	pick.Fields.Set("q", "0009")
	found = e.submit(pick)
	if !strings.Contains(found.str(), "Other v. Unrelated") || strings.Contains(found.str(), "Sample v. Example") {
		t.Fatalf("search by number: %s", found.Body)
	}
	pick.Fields.Set("q", "nothing-matches")
	if found = e.submit(pick); !strings.Contains(found.str(), "No matters found.") {
		t.Fatalf("no match: %s", found.Body)
	}
}

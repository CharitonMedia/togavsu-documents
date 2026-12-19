package acceptance

import (
	"net/http"
	"strings"
	"testing"

	documents "github.com/CharitonMedia/togavsu-documents"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// MOD-TPL-10: on the real core, a template's group question asks for a list, the for
// block makes one paragraph per entry, and the answers are never stored or logged.
func TestMODTPL10ForBlockOnCore(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Children notice", docx(para("Re: {{ matter.name }} for {{ client.full_name }}")+
		para("{% for child in answers.children %}")+para("Child {{ loop.index }}: {{ child.name }}")+para("{% endfor %}")+
		para("Served on {{ served_party.full_name }}.")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+tm.ID+"/questions", "", map[string]any{"questions": []map[string]any{
		{"name": "children", "type": "group", "label": "Children", "required": true, "fields": []map[string]any{
			{"name": "name", "type": "text", "label": "Child's full name", "required": true}}},
	}}), http.StatusOK)

	var run documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, w.Matter, map[string]any{"template_id": tm.ID, "served_party_id": w.RileyParty,
		"answers": map[string]any{"children": []map[string]any{{"name": "Testchild-Alpha"}, {"name": "Testchild-Beta"}}}}), http.StatusCreated), &run)
	got := k.text(run.FileIDs[0])
	for _, want := range []string{"Re: Sample v. Placeholder for Avery Sample", "Child 1: Testchild-Alpha", "Child 2: Testchild-Beta", "Served on Riley Placeholder."} {
		if !strings.Contains(got, want) {
			t.Fatalf("draft lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, "{%") {
		t.Fatalf("a block tag is left in the draft: %s", got)
	}
	k.nowhere("Testchild-Alpha")

	// A missing required answer refuses the run and publishes nothing.
	files := k.Count(`SELECT count(*) FROM core.files`)
	r := k.want(k.generate(coretest.Attorney, w.Matter, map[string]any{"template_id": tm.ID, "served_party_id": w.RileyParty}), http.StatusUnprocessableEntity)
	if !strings.Contains(r.Body, "answers.children") || k.Count(`SELECT count(*) FROM core.files`) != files {
		t.Fatalf("missing answer: %s", r.Body)
	}
}

// MOD-TPL-11: an undefined name stops the run naming it and its paragraph. A field the
// viewer can't read (a walled matter's values) is undefined, so the run stops rather
// than printing a blank. The contact identifier (SSN or EIN) fills for attorneys, staff
// and admins alike.
func TestMODTPL11UndefinedOnCore(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Typo letter", docx(para("Dear {{ client.full_nmae }}, about your matter")), nil)
	files, events := k.Count(`SELECT count(*) FROM core.files`), k.Count(`SELECT count(*) FROM core.events WHERE action = 'documents.generated'`)
	r := k.want(k.generate(coretest.Attorney, w.Matter, map[string]any{"template_id": tm.ID}), http.StatusUnprocessableEntity)
	if !strings.Contains(r.Body, "client.full_nmae") || !strings.Contains(r.Body, `Dear {{ client.full_nmae }}, about your matter`) || !strings.Contains(r.Body, "Typo letter") {
		t.Fatalf("refusal %s", r.Body)
	}
	if k.Count(`SELECT count(*) FROM core.files`) != files || k.Count(`SELECT count(*) FROM core.events WHERE action = 'documents.generated'`) != events {
		t.Fatal("a refused run published or wrote an event")
	}

	// Check the staff run even on a core that withholds the identifier.
	const synthetic = "900-55-0042"
	idTm := k.template(coretest.Attorney, "Identity affidavit", docx(para("Affiant {{ client.full_name }}, number {{ client.identifier }}.")), nil)
	k.Admin.Must(http.StatusOK, "PATCH", "/api/v1/contacts/"+w.Avery, map[string]any{"identifier": synthetic})
	staffContact := k.Staff.Must(http.StatusOK, "GET", "/api/v1/contacts/"+w.Avery, nil)
	wantText := "Affiant Avery Sample, number " + synthetic + "."
	for _, who := range []string{coretest.Attorney, coretest.Staff} {
		if who == coretest.Staff && staffContact.JSON["identifier"] != synthetic {
			files := k.Count(`SELECT count(*) FROM core.files`)
			refusal := k.want(k.generate(who, w.Matter, map[string]any{"template_id": idTm.ID}), http.StatusUnprocessableEntity)
			if !strings.Contains(refusal.Body, "client.identifier") || k.Count(`SELECT count(*) FROM core.files`) != files {
				t.Fatal("generation with a withheld identifier should report the missing field and publish no file")
			}
			preview := k.want(k.do(who, "POST", "/api/templates/"+idTm.ID+"/test", "", map[string]any{"matter_id": w.Matter}), http.StatusUnprocessableEntity)
			if !strings.Contains(preview.Body, "client.identifier") {
				t.Fatal("preview with a withheld identifier should report the missing field")
			}
			continue
		}
		var run documents.Run
		k.decode(k.want(k.generate(who, w.Matter, map[string]any{"template_id": idTm.ID}), http.StatusCreated), &run)
		if got := k.text(run.FileIDs[0]); !strings.Contains(got, wantText) {
			t.Fatalf("%s draft lacks the identifier", who)
		}
		preview := k.want(k.do(who, "POST", "/api/templates/"+idTm.ID+"/test", "", map[string]any{"matter_id": w.Matter}), http.StatusOK)
		if got := docText([]byte(preview.Body), "word/document.xml"); !strings.Contains(got, wantText) {
			t.Fatalf("%s preview lacks the identifier", who)
		}
	}
	k.nowhere(synthetic)

	// Staff outside the wall can't build values on the walled matter at all.
	tok := k.ctx(coretest.Staff, "")
	for _, p := range []string{"/templates/" + tm.ID + "/test?matter_id=" + k.Walled} {
		if res := k.doTok(tok, "GET", p, nil); res.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, res.Code)
		}
	}
	if res := k.doTok(tok, "POST", "/api/templates/"+tm.ID+"/test", map[string]any{"matter_id": k.Walled}); res.Code != http.StatusNotFound {
		t.Errorf("preview on the walled matter: %d", res.Code)
	}
}

// MOD-TPL-12: Test with matter returns a preview DOCX and makes no file, upload, run,
// event or stored answer.
func TestMODTPL12PreviewOnCore(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Preview letter", docx(para("{{ client.full_name }} in {{ matter.court }}: {{ answers.topic }}")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+tm.ID+"/questions", "", map[string]any{"questions": []map[string]any{
		{"name": "topic", "type": "text", "label": "Topic", "required": true}}}), http.StatusOK)

	pg := k.want(k.do(coretest.Attorney, "GET", "/templates/"+tm.ID+"/test?matter_id="+w.Matter, "", nil), http.StatusOK)
	if !strings.Contains(pg.Body, "Sample v. Placeholder") || !strings.Contains(pg.Body, "Topic") {
		t.Fatalf("test page: %s", pg.Body)
	}
	// The core audits its own read of the template body as a download; anything else
	// new in core.events, or any file, upload or run, means the preview filed something.
	other := `SELECT count(*) FROM core.events WHERE action <> 'file.downloaded'`
	files, uploads := k.Count(`SELECT count(*) FROM core.files`), k.Count(`SELECT count(*) FROM core.file_uploads`)
	events, runs := k.Count(other), k.moduleCount(`SELECT count(*) FROM generation_runs`)
	const topic = "Testtopic-Enrollment"
	r := k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+tm.ID+"/test", "", map[string]any{"matter_id": w.Matter,
		"answers": map[string]any{"topic": topic}}), http.StatusOK)
	if got := docText([]byte(r.Body), "word/document.xml"); !strings.Contains(got, "Avery Sample in Circuit Court: "+topic) {
		t.Fatalf("preview text %q", got)
	}
	if k.Count(`SELECT count(*) FROM core.files`) != files || k.Count(`SELECT count(*) FROM core.file_uploads`) != uploads ||
		k.Count(other) != events || k.moduleCount(`SELECT count(*) FROM generation_runs`) != runs {
		t.Fatal("Test with matter filed or recorded something")
	}
	k.nowhere(topic)
}

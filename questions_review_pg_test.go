package documents

import (
	"net/http"
	"strings"
	"testing"
)

// MOD-TPL-10 and MOD-TPL-12 in the browser: a required question with a condition
// carries no required attribute on the assemble or Test with matter page, so a blank
// answer the condition hides doesn't stop Generate or Make preview. The server still
// asks for it when the condition holds. The same goes for a question in a repeating
// group's row.
func TestPGMODTPL10ConditionalRequiredNotBlocking(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "School letter", makeDOCX(t, para("Kids: {{ answers.has_kids }} {{ answers.school }}")+
		para("{% for c in answers.children %}")+para("{{ c.name }} {{ c.grade }}")+para("{% endfor %}"), nil), nil)
	e.want(e.do(http.MethodPost, "/api/templates/"+tm.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "has_kids", "type": "yes_no", "label": "Any children?"},
		{"name": "school", "type": "text", "label": "School", "required": true,
			"when": map[string]any{"field": "has_kids", "op": "eq", "value": true}},
		{"name": "children", "type": "group", "label": "Children", "fields": []map[string]any{
			{"name": "name", "type": "text", "label": "Name", "required": true},
			{"name": "in_school", "type": "yes_no", "label": "In school?"},
			{"name": "grade", "type": "text", "label": "Grade", "required": true,
				"when": map[string]any{"field": "in_school", "op": "eq", "value": true}},
		}},
	}}), http.StatusOK)

	// noRequired fails when an input for a conditional question, in the form or in a
	// row Add copies, carries the required attribute.
	noRequired := func(where string, f pageForm) {
		t.Helper()
		for _, name := range f.Required {
			if name == "school" || strings.HasSuffix(name, ".grade") {
				t.Errorf("%s: %s is marked required", where, name)
			}
		}
		for _, m := range inputRe.FindAllStringSubmatch(f.Rows["children"], -1) {
			a := attrs(m[1])
			if _, req := a["required"]; req && strings.HasSuffix(a["name"], ".grade") {
				t.Errorf("%s: the row's %s is marked required", where, a["name"])
			}
		}
	}

	// Generate, with the box clear, the school blank and a child whose grade is blank.
	pg := e.page("/matter/new?matter_id="+e.matter.ID+"&template_id="+tm.ID, tok)
	e.want(pg, http.StatusOK)
	gen := formTo(t, pg.str(), "/api/matters/"+e.matter.ID+"/generate")
	noRequired("assemble page", gen)
	if _, ok := gen.Fields["school"]; !ok {
		t.Fatal("the assemble page lacks the school question")
	}
	n := gen.addRow(t, "children")
	gen.Fields.Set("children["+itoa(n)+"].name", "Jordan Sample")
	e.want(e.follow(e.submit(gen)), http.StatusOK)
	runs := e.do(http.MethodGet, "/api/matters/"+e.matter.ID+"/runs", tok, nil)
	var list struct {
		Data []Run `json:"data"`
	}
	runs.json(t, &list)
	if len(list.Data) == 0 || list.Data[0].Outcome != "succeeded" {
		t.Fatalf("runs: %s", runs.Body)
	}
	if got := strings.TrimSpace(e.fileText(list.Data[0].FileIDs[0])); got != "Kids: False None\nJordan Sample None" {
		t.Fatalf("got %q", got)
	}

	// With the box ticked, the server asks for the school, naming it.
	gen.Fields["has_kids"] = append(gen.Fields["has_kids"], "true")
	bad := e.submit(gen)
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "answers.school (an answer is required)") {
		t.Fatalf("school missing: %d %s", bad.Status, bad.Body)
	}
	// And for a row's grade once that row says the child is in school.
	gen.Fields.Set("school", "Testcounty Elementary")
	gen.Fields["children["+itoa(n)+"].in_school"] = append(gen.Fields["children["+itoa(n)+"].in_school"], "true")
	bad = e.submit(gen)
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "answers.children[0].grade (an answer is required)") {
		t.Fatalf("grade missing: %d %s", bad.Status, bad.Body)
	}

	// Make preview on the Test with matter page, the same way.
	pg = e.page("/templates/"+tm.ID+"/test?matter_id="+e.matter.ID, tok)
	e.want(pg, http.StatusOK)
	pv := formTo(t, pg.str(), "/api/templates/"+tm.ID+"/test")
	noRequired("Test with matter page", pv)
	res := e.submit(pv)
	if res.Status != http.StatusOK || res.Header.Get("Content-Type") != docxMedia {
		t.Fatalf("preview: %d %s", res.Status, res.Body)
	}
	pv.Fields["has_kids"] = append(pv.Fields["has_kids"], "true")
	bad = e.submit(pv)
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "answers.school") {
		t.Fatalf("preview with school missing: %d %s", bad.Status, bad.Body)
	}
}

// MOD-TPL-10: on the assemble page a money answer past cents in a group's entry is
// refused, naming that entry's question, and nothing is filed.
func TestPGMODTPL10GroupMoneyRefused(t *testing.T) {
	e := newEnv(t)
	tok := e.tok(e.staff)
	tm := e.uploadTemplate(tok, "Cost bill", makeDOCX(t, para("{% for c in answers.costs %}")+para("{{ c.amount }}")+para("{% endfor %}"), nil), nil)
	e.want(e.do(http.MethodPost, "/api/templates/"+tm.ID+"/questions", tok, map[string]any{"questions": []map[string]any{
		{"name": "costs", "type": "group", "label": "Costs", "fields": []map[string]any{{"name": "amount", "type": "money", "label": "Amount"}}},
	}}), http.StatusOK)
	files := len(e.core.Files)
	pg := e.page("/matter/new?matter_id="+e.matter.ID+"&template_id="+tm.ID, tok)
	gen := formTo(t, pg.str(), "/api/matters/"+e.matter.ID+"/generate")
	gen.Fields.Set("costs["+itoa(gen.addRow(t, "costs"))+"].amount", "12.34")
	gen.Fields.Set("costs["+itoa(gen.addRow(t, "costs"))+"].amount", "12.345")
	bad := e.submit(gen)
	if bad.Status != http.StatusUnprocessableEntity || !strings.Contains(bad.str(), "Cost bill: answers.costs[1].amount (money has at most two decimal places)") {
		t.Fatalf("group money: %d %s", bad.Status, bad.Body)
	}
	if len(e.core.Files) != files {
		t.Fatal("a refused run filed a document")
	}
}

package acceptance

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	documents "github.com/CharitonMedia/togavsu-documents"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// D03 (repair report M12): six agent reads — listAttorneys, listDrafts,
// listHeldFiles, listLibrary, listWidgetDrafts and searchTemplates — returned bare
// 404s. The module's OpenAPI document baked the /m/documents frame prefix into every
// path, while the core's dispatcher reads document paths as module-relative and
// prepends /m/{module} itself, so every tool call was doubled and fell through to the
// module mux's bare 404. The document shape is pinned without a database in
// agent_routes_test.go; these tests run the six operations against the real core with
// disposable synthetic fixtures, check them against the screens that call the same
// server-side functions, and hold the ownership and visibility rules in place:
// the admin reads stay admin-only, drafts answer only for matters the viewer can
// see and only rows the core still shows, and the library answers only what a
// person on the Templates tab would see.

const noMatter = "00000000-0000-7000-8000-000000000000"

func hasDraft(list []documents.Draft, id string) bool {
	return slices.ContainsFunc(list, func(d documents.Draft) bool { return d.FileID == id })
}

func hasTemplate(list []documents.Template, id string) bool {
	return slices.ContainsFunc(list, func(t documents.Template) bool { return t.ID == id })
}

// TestD03AgentReadsSix runs each of the six reads with valid arguments against seeded
// fixtures, then moves the fixtures (archive, trash) and re-checks the reads.
func TestD03AgentReadsSix(t *testing.T) {
	k := installed(t)
	k.needsGeneration()

	// An attorney profile fixture: the admin saves the coretest attorney's profile
	// with valid arguments.
	k.want(k.do(coretest.Admin, "POST", "/api/attorneys/"+k.Attorney.ID, "", map[string]string{
		"bar_number": "MO-4242", "bar_state": "MO", "courtesy_title": "Ms.", "signature_line": "Ada Attorney"}), http.StatusOK)

	// Library fixtures: two active templates (one tagged to the firm's practice
	// area), one archived, a package over the first, and a component.
	withdraw := k.template(coretest.Attorney, "Motion to withdraw", docx(para("{{matter_number}}")),
		map[string]string{"topics": "withdraw, counsel", "description": "Leave of court", "practice_area_ids": k.PracticeArea})
	engage := k.template(coretest.Attorney, "Engagement letter", docx(para("{{matter_number}}")),
		map[string]string{"topics": "intake"})
	archived := k.template(coretest.Attorney, "Withdrawn old", docx(para("x")), nil)
	k.want(k.do(coretest.Attorney, "POST", "/api/templates/"+archived.ID+"/archive", "", nil), http.StatusOK)
	var set documents.Package
	k.decode(k.want(k.do(coretest.Attorney, "POST", "/api/packages", "", map[string]any{"name": "Withdraw set", "template_ids": []string{withdraw.ID}}), http.StatusCreated), &set)
	caption := k.component(coretest.Attorney, "Caption", "caption", docx(para("Caption")))
	other := k.id(k.Admin.Must(http.StatusCreated, "POST", "/api/v1/practice-areas", map[string]any{"name": "Family law"}))

	// Draft fixtures: two generated files on the open matter. The second becomes the
	// held-file fixture once it is trashed.
	var kept, gone documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": withdraw.ID}), http.StatusCreated), &kept)
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": engage.ID}), http.StatusCreated), &gone)
	keptID, goneID := kept.FileIDs[0], gone.FileIDs[0]

	// listAttorneys: valid arguments, admin only. The screen draws the same list.
	var atts struct {
		Data []documents.Attorney `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Admin, "GET", "/api/attorneys", "", nil), http.StatusOK), &atts)
	if len(atts.Data) != 1 || atts.Data[0].UserID != k.Attorney.ID || atts.Data[0].Name != k.Attorney.Name ||
		atts.Data[0].BarNumber != "MO-4242" || atts.Data[0].BarState != "MO" || atts.Data[0].CourtesyTitle != "Ms." ||
		atts.Data[0].SignatureLine != "Ada Attorney" {
		t.Fatalf("attorneys %+v", atts.Data)
	}
	for _, who := range []string{coretest.Attorney, coretest.Staff} {
		if r := k.do(who, "GET", "/api/attorneys", "", nil); r.Code != http.StatusNotFound {
			t.Fatalf("%s: attorneys %d", who, r.Code)
		}
	}
	pg := k.want(k.do(coretest.Admin, "GET", "/attorneys", "", nil), http.StatusOK)
	if !strings.Contains(pg.Body, `value="MO-4242"`) || !strings.Contains(pg.Body, k.Attorney.Name) {
		t.Fatalf("attorneys page:\n%s", pg.Body)
	}

	// listDrafts: valid arguments — the default list, the matter filter, the status
	// filter — then the ownership rules.
	var drafts struct {
		Data []documents.Draft `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/drafts", "", nil), http.StatusOK), &drafts)
	if len(drafts.Data) != 2 || !hasDraft(drafts.Data, keptID) || !hasDraft(drafts.Data, goneID) {
		t.Fatalf("drafts %+v", drafts.Data)
	}
	var keptName, goneName string
	for _, d := range drafts.Data {
		if d.Status != "draft" || d.MatterID != k.Open {
			t.Fatalf("draft row %+v", d)
		}
		if d.FileID == keptID {
			keptName = d.Name
		} else {
			goneName = d.Name
		}
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/drafts?matter_id="+k.Open, "", nil), http.StatusOK), &drafts)
	if len(drafts.Data) != 2 {
		t.Fatalf("matter filter %+v", drafts.Data)
	}
	// The matter check runs as the viewer: a matter the caller can't see is refused,
	// and so is a bad status.
	if r := k.do(coretest.Attorney, "GET", "/api/drafts?matter_id="+noMatter, "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("invisible matter: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, "GET", "/api/drafts?status=bogus", "", nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad status: %d", r.Code)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/drafts?status=final", "", nil), http.StatusOK), &drafts)
	if len(drafts.Data) != 0 {
		t.Fatalf("final drafts %+v", drafts.Data)
	}

	// listWidgetDrafts: the window's drafts, and the screen draws the same rows.
	var widget struct {
		Data       []documents.Draft `json:"data"`
		WindowDays int               `json:"window_days"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/widget/drafts", "", nil), http.StatusOK), &widget)
	if widget.WindowDays != 30 || len(widget.Data) != 2 || !hasDraft(widget.Data, keptID) || !hasDraft(widget.Data, goneID) {
		t.Fatalf("widget %+v", widget)
	}
	wp := k.want(k.do(coretest.Attorney, "GET", "/widget/drafts", "", nil), http.StatusOK)
	if !strings.Contains(wp.Body, keptName) || !strings.Contains(wp.Body, goneName) {
		t.Fatalf("widget page:\n%s", wp.Body)
	}

	// listLibrary: the active library, then its visibility rules — archived rows are
	// hidden, the practice-area filter serves an item that names the area or none,
	// and the text filter matches name, topics and description.
	var lib documents.LibraryList
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library", "", nil), http.StatusOK), &lib)
	if !hasTemplate(lib.Templates, withdraw.ID) || !hasTemplate(lib.Templates, engage.ID) || hasTemplate(lib.Templates, archived.ID) {
		t.Fatalf("library templates %+v", lib.Templates)
	}
	if !slices.ContainsFunc(lib.Packages, func(p documents.Package) bool { return p.ID == set.ID }) {
		t.Fatalf("library packages %+v", lib.Packages)
	}
	if !slices.ContainsFunc(lib.Components, func(c documents.Component) bool { return c.ID == caption.ID }) {
		t.Fatalf("library components %+v", lib.Components)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library?q=withdraw", "", nil), http.StatusOK), &lib)
	if len(lib.Templates) != 1 || !hasTemplate(lib.Templates, withdraw.ID) {
		t.Fatalf("q=withdraw %+v", lib.Templates)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library?status=any", "", nil), http.StatusOK), &lib)
	if !hasTemplate(lib.Templates, archived.ID) {
		t.Fatalf("status=any hides the archived template: %+v", lib.Templates)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library?doc_class=pleading", "", nil), http.StatusOK), &lib)
	if len(lib.Templates) != 0 {
		t.Fatalf("doc_class=pleading %+v", lib.Templates)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library?practice_area_id="+other, "", nil), http.StatusOK), &lib)
	if hasTemplate(lib.Templates, withdraw.ID) || !hasTemplate(lib.Templates, engage.ID) {
		t.Fatalf("practice_area_id=%s: %+v", other, lib.Templates)
	}
	tp := k.want(k.do(coretest.Attorney, "GET", "/templates", "", nil), http.StatusOK)
	if !strings.Contains(tp.Body, "Motion to withdraw") || !strings.Contains(tp.Body, "Withdraw set") ||
		!strings.Contains(tp.Body, "Caption") || strings.Contains(tp.Body, "Withdrawn old") {
		t.Fatalf("templates page:\n%s", tp.Body)
	}

	// searchTemplates: a matching query, a query nothing matches, and no query. The
	// search screen draws the same hits.
	var hits struct {
		Data []struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Link        string `json:"link"`
		} `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/search?q=withdraw", "", nil), http.StatusOK), &hits)
	if len(hits.Data) != 1 || hits.Data[0].ID != withdraw.ID || hits.Data[0].Title != "Motion to withdraw" ||
		hits.Data[0].Description != "Leave of court" || !strings.Contains(hits.Data[0].Link, "template_id="+withdraw.ID) {
		t.Fatalf("search hits %+v", hits.Data)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/search?q=Engagement", "", nil), http.StatusOK), &hits)
	if len(hits.Data) != 1 || hits.Data[0].ID != engage.ID {
		t.Fatalf("search Engagement %+v", hits.Data)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/search?q=zzz-no-such-token", "", nil), http.StatusOK), &hits)
	if len(hits.Data) != 0 {
		t.Fatalf("search misses %+v", hits.Data)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/search", "", nil), http.StatusOK), &hits)
	if len(hits.Data) != 0 {
		t.Fatalf("search without q %+v", hits.Data)
	}
	sp := k.want(k.do(coretest.Attorney, "GET", "/search?q=withdraw", "", nil), http.StatusOK)
	if !strings.Contains(sp.Body, "Motion to withdraw") || strings.Contains(sp.Body, "Withdrawn old") {
		t.Fatalf("search page:\n%s", sp.Body)
	}

	// listHeldFiles and the ownership rule the drafts read holds: trash the second
	// generated file and the drafts, the widget and the drafts screen all drop it,
	// while the admin's release list picks it up.
	k.Attorney.Must(http.StatusOK, "POST", "/api/v1/files/"+goneID+"/trash", nil)
	k.DeliverEvents()
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/drafts", "", nil), http.StatusOK), &drafts)
	if len(drafts.Data) != 1 || !hasDraft(drafts.Data, keptID) {
		t.Fatalf("drafts after trash %+v", drafts.Data)
	}
	dp := k.want(k.do(coretest.Attorney, "GET", "/drafts", "", nil), http.StatusOK)
	if !strings.Contains(dp.Body, keptName) || strings.Contains(dp.Body, goneName) {
		t.Fatalf("drafts page after trash:\n%s", dp.Body)
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/widget/drafts", "", nil), http.StatusOK), &widget)
	if len(widget.Data) != 1 || !hasDraft(widget.Data, keptID) {
		t.Fatalf("widget after trash %+v", widget.Data)
	}
	var held struct {
		Data []documents.Held `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Admin, "GET", "/api/release", "", nil), http.StatusOK), &held)
	if len(held.Data) != 1 || held.Data[0].FileID != goneID || held.Data[0].Name == "" ||
		!slices.Contains(held.Data[0].Kinds, "generated file") {
		t.Fatalf("held %+v", held.Data)
	}
	for _, who := range []string{coretest.Attorney, coretest.Staff} {
		if r := k.do(who, "GET", "/api/release", "", nil); r.Code != http.StatusNotFound {
			t.Fatalf("%s: release %d", who, r.Code)
		}
	}
	rp := k.want(k.do(coretest.Admin, "GET", "/release", "", nil), http.StatusOK)
	if !strings.Contains(rp.Body, "/api/release/"+goneID) || !strings.Contains(rp.Body, goneName) {
		t.Fatalf("release page:\n%s", rp.Body)
	}
}

// TestD03AgentReadsViaMCP dispatches the six reads the way an agent does: the core's
// /mcp endpoint lists the module's OpenAPI document as tools, and a call names the
// tool and sends the tool_revision its list gave. This is the exact path the repair
// report's bare 404s travelled — the doubled /m/documents prefix fell through to the
// module mux — so it is the closest check to the report itself.
func TestD03AgentReadsViaMCP(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	tm := k.template(coretest.Attorney, "Motion to withdraw", docx(para("{{matter_number}}")),
		map[string]string{"topics": "withdraw", "description": "Leave of court"})
	var run documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": tm.ID}), http.StatusCreated), &run)

	reads := []struct {
		op    string
		name  string
		query map[string]string
	}{
		{"listAttorneys", "documents__listAttorneys", nil},
		{"listDrafts", "documents__listDrafts", nil},
		{"listHeldFiles", "documents__listHeldFiles", nil},
		{"listLibrary", "documents__listLibrary", nil},
		{"listWidgetDrafts", "documents__listWidgetDrafts", nil},
		{"searchTemplates", "documents__searchTemplates", map[string]string{"q": "withdraw"}},
	}

	// The admin's tools/list shows all six, each declaring the revision its call sends.
	list := k.As(coretest.Admin).Must(http.StatusOK, "POST", "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	rev := map[string]string{}
	tools, _ := list.JSON["result"].(map[string]any)["tools"].([]any)
	for _, tool := range tools {
		tl, _ := tool.(map[string]any)
		name, _ := tl["name"].(string)
		schema, _ := tl["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		tr, _ := props["tool_revision"].(map[string]any)
		if c, ok := tr["const"].(string); ok {
			rev[name] = c
		}
	}
	for _, read := range reads {
		if _, ok := rev[read.name]; !ok {
			t.Errorf("%s: tools/list has no %s", read.op, read.name)
		}
	}

	// Each call answers with its fixtures' data, never a bare 404 or an error result.
	call := func(read struct {
		op    string
		name  string
		query map[string]string
	}) map[string]any {
		args := map[string]any{}
		if r, ok := rev[read.name]; ok {
			args["tool_revision"] = r
		}
		if len(read.query) > 0 {
			args["query"] = read.query
		}
		r := k.As(coretest.Admin).Must(http.StatusOK, "POST", "/mcp", map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{"name": read.name, "arguments": args}})
		if r.JSON["error"] != nil {
			t.Fatalf("%s: rpc error: %s", read.op, r.Body)
		}
		result, _ := r.JSON["result"].(map[string]any)
		if result == nil {
			t.Fatalf("%s: no result: %s", read.op, r.Body)
		}
		if isErr, _ := result["isError"].(bool); isErr {
			t.Fatalf("%s: isError: %s", read.op, r.Body)
		}
		sc, _ := result["structuredContent"].(map[string]any)
		if sc == nil {
			t.Fatalf("%s: no structuredContent: %s", read.op, r.Body)
		}
		return sc
	}
	data := func(sc map[string]any) []any {
		d, _ := sc["data"].([]any)
		return d
	}
	id := func(row any) string {
		m, _ := row.(map[string]any)
		for _, key := range []string{"file_id", "id", "user_id"} {
			if s, _ := m[key].(string); s != "" {
				return s
			}
		}
		return ""
	}
	for _, read := range reads {
		switch read.op {
		case "listAttorneys":
			d := data(call(read))
			if len(d) != 1 || id(d[0]) != k.Attorney.ID {
				t.Fatalf("listAttorneys: %+v", d)
			}
		case "listDrafts":
			d := data(call(read))
			if len(d) != 1 || id(d[0]) != run.FileIDs[0] {
				t.Fatalf("listDrafts: %+v", d)
			}
		case "listHeldFiles":
			if d := data(call(read)); len(d) != 0 {
				t.Fatalf("listHeldFiles: %+v", d)
			}
		case "listLibrary":
			sc := call(read)
			ts, _ := sc["templates"].([]any)
			if len(ts) != 1 || id(ts[0]) != tm.ID {
				t.Fatalf("listLibrary: %+v", sc)
			}
		case "listWidgetDrafts":
			sc := call(read)
			if d := data(sc); len(d) != 1 || id(d[0]) != run.FileIDs[0] {
				t.Fatalf("listWidgetDrafts: %+v", sc)
			}
		case "searchTemplates":
			d := data(call(read))
			if len(d) != 1 || id(d[0]) != tm.ID {
				t.Fatalf("searchTemplates: %+v", d)
			}
		}
	}
}

// TestD03AgentReadsEmpty checks the empty results of the six reads on a kit with no
// fixtures: empty lists, never null, and the one list that is never empty because
// the core's user directory always holds the enrolled attorney.
func TestD03AgentReadsEmpty(t *testing.T) {
	k := installed(t)
	k.needs("CORE-19", "CORE-20")
	var drafts struct {
		Data []documents.Draft `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/drafts", "", nil), http.StatusOK), &drafts)
	if drafts.Data == nil || len(drafts.Data) != 0 {
		t.Fatalf("drafts %+v", drafts.Data)
	}
	var widget struct {
		Data       []documents.Draft `json:"data"`
		WindowDays int               `json:"window_days"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/widget/drafts", "", nil), http.StatusOK), &widget)
	if widget.Data == nil || widget.WindowDays != 30 {
		t.Fatalf("widget %+v", widget)
	}
	var hits struct {
		Data []map[string]string `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/search?q=zzz-no-such-token", "", nil), http.StatusOK), &hits)
	if hits.Data == nil || len(hits.Data) != 0 {
		t.Fatalf("search %+v", hits.Data)
	}
	var lib documents.LibraryList
	k.decode(k.want(k.do(coretest.Attorney, "GET", "/api/library", "", nil), http.StatusOK), &lib)
	if len(lib.Templates) != 0 || len(lib.Packages) != 0 || len(lib.Components) != 0 {
		t.Fatalf("library %+v", lib)
	}
	var held struct {
		Data []documents.Held `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Admin, "GET", "/api/release", "", nil), http.StatusOK), &held)
	if held.Data == nil || len(held.Data) != 0 {
		t.Fatalf("held %+v", held.Data)
	}
	var atts struct {
		Data []documents.Attorney `json:"data"`
	}
	k.decode(k.want(k.do(coretest.Admin, "GET", "/api/attorneys", "", nil), http.StatusOK), &atts)
	if len(atts.Data) != 1 || atts.Data[0].UserID != k.Attorney.ID || atts.Data[0].BarNumber != "" {
		t.Fatalf("attorneys %+v", atts.Data)
	}
}

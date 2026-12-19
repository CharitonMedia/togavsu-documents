package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	documents "github.com/CharitonMedia/togavsu-documents"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var panelOrder = regexp.MustCompile(`data-panel="([a-z-]+)"`)

// panels lists the panels a screen draws, in order.
func panels(body string) []string {
	var out []string
	for _, m := range panelOrder.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

// Every screen the module serves in a frame is arranged per person on the real core
// (PRD 8.6): the core lists each page, the screen draws the standard order with the
// setup bar, a staff member's Customize click moves a panel on that person's screen
// only, and an agent reaches the same arrangement through the core's layout API.
func TestScreenLayouts(t *testing.T) {
	k := installed(t)
	staff := k.ctx(coretest.Staff, k.Open)

	list := k.Staff.Must(http.StatusOK, "GET", "/api/v1/layout-pages", nil)
	for _, page := range []string{"templates", "template", "package", "component", "drafts", "matter", "pick", "file", "quick", "search", "test-pick", "assemble", "test"} {
		if !strings.Contains(list.Body, `"`+modulekit.LayoutPageID(documents.ID, page)+`"`) {
			t.Fatalf("layout-pages doesn't list %s: %s", page, list.Body)
		}
	}

	screen := "/matter?matter_id=" + url.QueryEscape(k.Open)
	r := k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"actions", "runs", "files"}) {
		t.Fatalf("standard order: %v", got)
	}
	for _, want := range []string{`id="page-setups"`, `id="edit-layout"`, `href="` + modulekit.CoreStylesheet + `"`} {
		if !strings.Contains(r.Body, want) {
			t.Fatalf("the matter tab has no %s", want)
		}
	}
	edit := k.want(k.doTok(staff, "GET", screen+"&edit=1", nil), http.StatusOK)
	if !strings.Contains(edit.Body, `action="/m/documents/layout/panel"`) || !strings.Contains(edit.Body, `id="hidden-panels"`) {
		t.Fatal("Customize shows no panel buttons")
	}

	// Staff move Files above Recent runs with the panel's Move up button.
	back := "/m/documents" + screen + "&context=stale"
	move := url.Values{"context": {staff}, "page": {"matter"}, "back": {back}, "panel": {"files"}, "op": {modulekit.PanelUp}, "past": {"runs"}, "edit": {"1"}}
	res := k.doTok(staff, "POST", "/layout/panel", move)
	if res.Code != http.StatusSeeOther || !strings.Contains(res.Loc, "context="+url.QueryEscape(staff)) || !strings.Contains(res.Loc, "edit=1") {
		t.Fatalf("move: status %d, back path %q", res.Code, pathOnly(res.Loc))
	}
	r = k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"actions", "files", "runs"}) {
		t.Fatalf("after Move up: %v", got)
	}
	// Hiding a panel leaves it off the screen.
	hide := url.Values{"context": {staff}, "page": {"matter"}, "back": {back}, "panel": {"actions"}, "op": {modulekit.PanelHide}}
	k.want(k.doTok(staff, "POST", "/layout/panel", hide), http.StatusSeeOther)
	r = k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"files", "runs"}) {
		t.Fatalf("after Hide: %v", got)
	}

	// The attorney's screen is untouched: an arrangement is one person's.
	r = k.want(k.do(coretest.Attorney, "GET", screen, k.Open, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"actions", "runs", "files"}) {
		t.Fatalf("the attorney's order changed: %v", got)
	}

	// An agent reads the staff member's arrangement through the core's layout API.
	page := modulekit.LayoutPageID(documents.ID, "matter")
	me := k.Staff.Must(http.StatusOK, "GET", "/api/v1/me/layout?page="+url.QueryEscape(page), nil)
	if !strings.Contains(me.Body, `"files"`) {
		t.Fatalf("me/layout: %s", me.Body)
	}

	// Reset puts the standard layout back.
	reset := url.Values{"context": {staff}, "page": {"matter"}, "back": {back}, "setup_id": {string(modulekit.LayoutStandard)}}
	k.want(k.doTok(staff, "POST", "/layout/reset", reset), http.StatusSeeOther)
	r = k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"actions", "runs", "files"}) {
		t.Fatalf("after Reset: %v", got)
	}

	// The module's agent endpoints: with layouts:read and layouts:write the core answers
	// the arrangement after a change, and the screen draws it.
	agent := k.want(k.doTok(staff, "POST", "/api/layouts/matter/panels/runs/hide", map[string]any{}), http.StatusOK)
	if !strings.Contains(agent.Body, `"panels"`) || strings.Contains(agent.Body, "acknowledged") {
		t.Fatalf("agent hide: %s", agent.Body)
	}
	r = k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"actions", "files"}) {
		t.Fatalf("after agent hide: %v", got)
	}
	read := k.want(k.doTok(staff, "GET", "/api/layouts/matter", nil), http.StatusOK)
	if !strings.Contains(read.Body, `"page":"`+page+`"`) {
		t.Fatalf("agent read: %s", read.Body)
	}
	k.want(k.doTok(staff, "GET", "/api/layouts/widget", nil), http.StatusNotFound)
	k.want(k.doTok(staff, "POST", "/api/layouts/matter/reset", map[string]any{"setup_id": string(modulekit.LayoutStandard)}), http.StatusOK)

	// A named default: save the current arrangement (Recent runs hidden) as the default,
	// show the panel again, and Reset with no choice opens the default. A second save
	// under the same name is a conflict, and the page's saved setups have a limit.
	k.want(k.doTok(staff, "POST", "/api/layouts/matter/panels/runs/hide", map[string]any{}), http.StatusOK)
	saved := k.want(k.doTok(staff, "POST", "/api/layouts/matter/setups", map[string]any{"name": "Drafting", "default": true}), http.StatusOK)
	var arr modulekit.LayoutArrangement
	if err := json.Unmarshal([]byte(saved.Body), &arr); err != nil || arr.SetupLimit < 1 {
		t.Fatalf("save: %v %s", err, saved.Body)
	}
	k.want(k.doTok(staff, "POST", "/api/layouts/matter/panels/runs/show", map[string]any{}), http.StatusOK)
	if got := panels(k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK).Body); len(got) != 3 {
		t.Fatalf("after show: %v", got)
	}
	k.want(k.doTok(staff, "POST", "/api/layouts/matter/reset", map[string]any{}), http.StatusOK)
	if got := panels(k.want(k.doTok(staff, "GET", screen, nil), http.StatusOK).Body); !slices.Equal(got, []string{"actions", "files"}) {
		t.Fatalf("Reset to the named default: %v", got)
	}
	if dup := k.doTok(staff, "POST", "/api/layouts/matter/setups", map[string]any{"name": "Drafting"}); dup.Code != http.StatusConflict || !strings.Contains(dup.Body, `"conflict"`) {
		t.Fatalf("duplicate name: %d %s", dup.Code, dup.Body)
	}
	for i := 2; i <= arr.SetupLimit; i++ {
		k.want(k.doTok(staff, "POST", "/api/layouts/matter/setups", map[string]any{"name": fmt.Sprintf("Setup %d", i)}), http.StatusOK)
	}
	if full := k.doTok(staff, "POST", "/api/layouts/matter/setups", map[string]any{"name": "One too many"}); full.Code != http.StatusConflict || !strings.Contains(full.Body, "layout_limit") {
		t.Fatalf("setup limit: %d %s", full.Code, full.Body)
	}
	k.want(k.doTok(staff, "POST", "/api/layouts/matter/reset", map[string]any{"setup_id": string(modulekit.LayoutStandard)}), http.StatusOK)

	// The Templates tab draws its five panels in order.
	r = k.want(k.doTok(staff, "GET", "/templates", nil), http.StatusOK)
	if got := panels(r.Body); !slices.Equal(got, []string{"search", "actions", "templates", "packages", "components"}) {
		t.Fatalf("templates tab: %v", got)
	}
	// Only firm users reach the layout forms, like every other module page.
	if c := k.ctx(coretest.Accountant, ""); c != "" {
		k.want(k.doTok(c, "POST", "/layout/panel", url.Values{"context": {c}, "page": {"matter"}, "panel": {"files"}, "op": {modulekit.PanelHide}}), http.StatusNotFound)
	}
}

// The forms after a pick are arranged too: Assemble (after a template or package) and
// Test with matter (after a matter) draw their panels in order with the setup bar, and
// with Values to use hidden, the form lists the values it will send by its button.
func TestAssembleAndTestScreenLayouts(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Layout letter", docx(para("Client: {{client_full_name}}")), nil)
	staff := k.ctx(coretest.Staff, w.Matter)
	for _, c := range []struct {
		page, screen, values string
		order                []string
	}{
		{"assemble", "/matter/new?matter_id=" + url.QueryEscape(w.Matter) + "&template_id=" + url.QueryEscape(tm.ID), "options", []string{"summary", "options", "generate"}},
		{"test", "/templates/" + tm.ID + "/test?matter_id=" + url.QueryEscape(w.Matter), "options", []string{"about", "options", "preview", "links"}},
	} {
		r := k.doTok(staff, "GET", c.screen, nil)
		if got := panels(r.Body); r.Code != http.StatusOK || !slices.Equal(got, c.order) || !strings.Contains(r.Body, `id="page-setups"`) || strings.Contains(r.Body, `data-summary="submit"`) {
			t.Fatalf("%s standard: status %d, panels %v, setup bar %v", c.page, r.Code, got, strings.Contains(r.Body, `id="page-setups"`))
		}
		k.want(k.doTok(staff, "POST", "/api/layouts/"+c.page+"/panels/"+c.values+"/hide", map[string]any{}), http.StatusOK)
		r = k.doTok(staff, "GET", c.screen, nil)
		got := panels(r.Body)
		if r.Code != http.StatusOK || slices.Contains(got, c.values) || !strings.Contains(r.Body, `data-summary="submit"`) || !strings.Contains(r.Body, "Templates: Layout letter") {
			t.Fatalf("%s with Values to use hidden: status %d, panels %v, summary %v", c.page, r.Code, got, strings.Contains(r.Body, `data-summary="submit"`))
		}
		k.want(k.doTok(staff, "POST", "/api/layouts/"+c.page+"/reset", map[string]any{"setup_id": string(modulekit.LayoutStandard)}), http.StatusOK)
	}
}

// pathOnly is an address without its query, for a test failure's message.
func pathOnly(s string) string {
	if u, err := url.Parse(s); err == nil {
		return u.Path
	}
	return ""
}

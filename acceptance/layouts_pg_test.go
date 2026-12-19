package acceptance

import (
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
	for _, page := range []string{"templates", "template", "package", "component", "drafts", "matter", "pick", "file", "quick", "search"} {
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
		t.Fatalf("move: %d %q", res.Code, res.Loc)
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

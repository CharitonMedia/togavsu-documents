package documents

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every panel a layout page declares has a body template, and the manifest declares
// the screens the module arranges.
func TestLayoutPagesHaveTemplates(t *testing.T) {
	want := []string{"templates", "template", "package", "component", "drafts", "matter", "pick", "file", "quick", "search", "test-pick", "assemble", "test"}
	if len(layoutPages) != len(want) {
		t.Fatalf("layout pages: %d, want %d", len(layoutPages), len(want))
	}
	for _, id := range want {
		p, ok := layoutPages[id]
		if !ok {
			t.Fatalf("the manifest has no layout page %s", id)
		}
		for _, panel := range p.Panels {
			if pages.Lookup(id+"."+panel.ID) == nil {
				t.Fatalf("no template %s.%s", id, panel.ID)
			}
		}
	}
}

// With no core to ask, a screen draws its panels in the declared order with no setup
// bar, so the screen still works.
func TestLayoutFallback(t *testing.T) {
	core := httptest.NewServer(http.NotFoundHandler())
	core.Close()
	ctx := fakeToken(t)
	s := New(Config{Core: core.URL, Token: fakeToken(t)})
	r := httptest.NewRequest(http.MethodGet, "/quick/new?context="+ctx, nil)
	sc, err := s.arrange(r, "quick", pageData{Context: ctx, Data: map[string]any{"Q": "", "Matters": []coreMatter{}}})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Arranged || sc.Bar != "" || len(sc.Side) != 0 || len(sc.Main) != len(layoutPages["quick"].Panels) {
		t.Fatalf("fallback: %+v", sc)
	}
	for i, p := range layoutPages["quick"].Panels {
		if sc.Main[i].ID != p.ID || sc.Main[i].Buttons != "" {
			t.Fatalf("panel %d: %s, want %s", i, sc.Main[i].ID, p.ID)
		}
	}
	if !strings.Contains(string(sc.Main[len(sc.Main)-1].Body), "No matters found.") {
		t.Fatalf("matters panel: %s", sc.Main[len(sc.Main)-1].Body)
	}
}

// A core that takes the connection and never answers doesn't hold the screen: after
// layoutWait it draws the manifest's order with no setup bar.
func TestLayoutReadIsBounded(t *testing.T) {
	stop := make(chan struct{})
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(core.Close)
	t.Cleanup(func() { close(stop) })
	ctx := fakeToken(t)
	s := New(Config{Core: core.URL, Token: fakeToken(t)})
	r := httptest.NewRequest(http.MethodGet, "/quick/new?context="+ctx, nil)
	start := time.Now()
	sc, err := s.arrange(r, "quick", pageData{Context: ctx, Data: map[string]any{"Q": "", "Matters": []coreMatter{}}})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if took > layoutWait+2*time.Second {
		t.Fatalf("the screen waited %s for the layout", took)
	}
	if sc.Arranged || sc.Bar != "" || len(sc.Main) != len(layoutPages["quick"].Panels) || sc.Main[0].ID != "find" {
		t.Fatalf("stalled core: %+v", sc)
	}
}

// renderScreen draws the matter tab as arrangedPage does, for request r and viewer tok.
func renderScreen(t *testing.T, s *Server, r *http.Request, tok string) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.arrangedPage(w, r, viewer{UserID: "user-staff", Roles: []string{"staff"}, Token: tok}, "matter", "Documents", &coreMatter{ID: "matter-1"}, map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("screen: status %d", w.Code)
	}
	return w.Body.String()
}

// The screen asks for the layout of the viewer the guard verified: a screen opened with
// the header alone still gets that viewer's arrangement, and a different token in the
// address is not used for the layout or the screen's links.
func TestLayoutUsesTheVerifiedToken(t *testing.T) {
	fc, s := newLayoutCore(t)
	r := httptest.NewRequest(http.MethodGet, "/matter?matter_id=matter-1", nil)
	r.Header.Set("X-Togavsu-Context-Token", fc.viewer)
	if body := renderScreen(t, s, r, fc.viewer); !strings.Contains(body, `id="page-setups"`) || !strings.Contains(body, "context="+fc.viewer) {
		t.Fatal("a header-only screen drew no setup bar")
	}
	other := fakeToken(t)
	r = httptest.NewRequest(http.MethodGet, "/matter?matter_id=matter-1&context="+other, nil)
	body := renderScreen(t, s, r, fc.viewer)
	if !strings.Contains(body, `id="page-setups"`) || strings.Contains(body, other) {
		t.Fatal("the screen used the address's token, not the verified one")
	}
}

// With every main panel hidden, a side panel still sits in the side column, and the
// screen doesn't say that every panel is hidden. The page follows the device's dark
// mode, so the core's cards are dark when the module's text is light.
func TestLayoutSideOnlyScreen(t *testing.T) {
	fc, s := newLayoutCore(t)
	fc.hidden["actions"], fc.hidden["runs"] = true, true
	fc.side["files"] = true
	r := httptest.NewRequest(http.MethodGet, "/matter?matter_id=matter-1&context="+fc.viewer, nil)
	body := renderScreen(t, s, r, fc.viewer)
	main := strings.Index(body, `<div class="matter-main">`)
	side := strings.Index(body, `<aside class="matter-side"`)
	files := strings.Index(body, `data-panel="files"`)
	if main < 0 || side < main || files < side || strings.Contains(body, "Every panel on this page is hidden") {
		t.Fatal("the side panel is not in the side column")
	}
	if !strings.Contains(body, `<html lang="en" data-mode="device">`) {
		t.Fatal("the arranged page doesn't set the core's color mode")
	}
}

// newPageLayoutCore is a fake core that answers the layout of page, in its declared order.
func newPageLayoutCore(t *testing.T, page string) (*layoutCore, *Server) {
	t.Helper()
	fc, s := newLayoutCore(t)
	fc.page, fc.order = page, nil
	for _, p := range layoutPages[page].Panels {
		fc.order = append(fc.order, p.ID)
	}
	return fc, s
}

var drawnPanel = regexp.MustCompile(`data-panel="([a-z-]+)"`)

func drawnPanels(body string) []string {
	var out []string
	for _, m := range drawnPanel.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

// The Assemble and Test with matter forms are arranged screens. When the person hides
// Values to use (or the panel that lists the templates), the form still sends the
// chosen served party and filing date, so it lists them, with the templates, right by
// its button; with every panel shown there is no extra list.
func TestAssembleAndTestKeepSubmittedValuesInView(t *testing.T) {
	data := map[string]any{
		"A": &Assembly{Templates: []Template{{ID: "tpl-1", Name: "Engagement letter"}},
			Parties: []partyView{{ID: "party-1", Name: "Pat Sample", Role: "opposing"}}},
		"In": generateInput{TemplateID: "tpl-1", ServedPartyID: "party-1", FilingDate: "2026-12-01"},
		"T":  Template{ID: "tpl-1", Name: "Engagement letter"}, "Questions": template.HTML(""), "Repeating": false,
	}
	for page, button := range map[string]string{"assemble": "<button>Generate</button>", "test": "<button>Make preview</button>"} {
		t.Run(page, func(t *testing.T) {
			fc, s := newPageLayoutCore(t, page)
			draw := func() string {
				t.Helper()
				r := httptest.NewRequest(http.MethodGet, "/matter/new?matter_id=matter-1&template_id=tpl-1&context="+fc.viewer, nil)
				w := httptest.NewRecorder()
				s.arrangedPage(w, r, viewer{UserID: "user-staff", Roles: []string{"staff"}, Token: fc.viewer}, page, "Assemble", &coreMatter{ID: "matter-1"}, data)
				if w.Code != http.StatusOK {
					t.Fatalf("screen: status %d", w.Code)
				}
				return w.Body.String()
			}
			body := draw()
			if got := drawnPanels(body); !slices.Equal(got, fc.order) || !strings.Contains(body, `id="page-setups"`) || strings.Contains(body, `data-summary="submit"`) {
				t.Fatalf("standard: panels %v, want %v, summary %v", got, fc.order, strings.Contains(body, `data-summary="submit"`))
			}
			fc.hidden["options"] = true
			body = draw()
			sum, btn := strings.Index(body, `data-summary="submit"`), strings.Index(body, button)
			if got := drawnPanels(body); slices.Contains(got, "options") || sum < 0 || btn < sum {
				t.Fatalf("Values to use hidden: panels %v, summary at %d, button at %d", got, sum, btn)
			}
			for _, want := range []string{"Templates: Engagement letter", "Served party: Pat Sample", "Filing date: 2026-12-01", `name="served_party_id" value="party-1"`} {
				if !strings.Contains(body[strings.LastIndex(body[:btn], "<form"):btn], want) {
					t.Fatalf("Values to use hidden: the form doesn't show %q by its button", want)
				}
			}
		})
	}
}

// On an arranged screen that follows the device's dark mode, the core's light .notice
// and .customize-hint backgrounds are replaced with dark ones, so the module's light
// text stays readable.
func TestDarkModeCoreNoticeClasses(t *testing.T) {
	css, err := os.ReadFile("pages/style.css")
	if err != nil {
		t.Fatal(err)
	}
	dark := string(css)[strings.LastIndex(string(css), "@media (prefers-color-scheme: dark)"):]
	for _, want := range []string{":root[data-mode=device] .notice { background: #1d3a25;", ":root[data-mode=device] .customize-hint { background: #3a3220;"} {
		if !strings.Contains(dark, want) {
			t.Fatalf("no dark rule %q", want)
		}
	}
}

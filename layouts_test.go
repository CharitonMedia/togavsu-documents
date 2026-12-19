package documents

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every panel a layout page declares has a body template, and the manifest declares
// the screens the module arranges.
func TestLayoutPagesHaveTemplates(t *testing.T) {
	want := []string{"templates", "template", "package", "component", "drafts", "matter", "pick", "file", "quick", "search"}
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

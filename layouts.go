package documents

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layouts (PRD 8.6). Each screen listed under layout_pages in the manifest is
// drawn as panels in the viewer's order: the core keeps every person's arrangement and
// saved setups, so a paralegal and an attorney can each put the parts they use first.
// The setup bar and Customize buttons are the kit's plain forms; they post to
// /m/documents/layout/..., which makes the change as the viewer and sends the frame
// back to the screen. A layout changes only the order and what is shown; every read
// still goes to the core as the viewer.

// layoutAction is the frame address the layout forms post to.
const layoutAction = Prefix + "/layout"

// layoutPages are the manifest's layout_pages by id: each screen's panels in the order
// the screen draws them before anyone arranges it.
var layoutPages = func() map[string]modulekit.LayoutPage {
	files, err := Files()
	if err != nil {
		panic(err)
	}
	m, err := modulekit.ParseManifest(files["togavsu-module.yaml"])
	if err != nil {
		panic(err)
	}
	out := map[string]modulekit.LayoutPage{}
	for _, p := range m.LayoutPages {
		out[p.ID] = p
	}
	return out
}()

func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// standardView is page as the manifest declares it, with no setup bar: what a screen
// draws when the core can't give the viewer's arrangement, so the screen still works.
func standardView(page string) modulekit.LayoutView {
	lp := layoutPages[page]
	a := modulekit.LayoutArrangement{Page: modulekit.LayoutPageID(ID, page), Title: lp.Title}
	for _, p := range lp.Panels {
		col := "main"
		if p.Side {
			col = "side"
		}
		a.Panels = append(a.Panels, modulekit.LayoutPanel{ID: p.ID, Title: p.Title, Tab: p.Tab, Column: col, Side: p.Side, Hidden: p.Hidden})
	}
	return modulekit.LayoutView{Page: page, Arrangement: a}
}

// screen is an arranged page: the setup bar, the shown panels of each column in the
// viewer's order with their bodies drawn, and the Customize list of hidden panels.
type screen struct {
	Page     string
	Arranged bool
	Editing  bool
	Bar      template.HTML
	Main     []screenPanel
	Side     []screenPanel
	Hidden   template.HTML
}

type screenPanel struct {
	ID, Title string
	Buttons   template.HTML
	Body      template.HTML
}

// arrangedPage draws a layout page: each shown panel's body is the template
// "<page>.<panel>" run with the page's data, placed in the viewer's order.
func (s *Server) arrangedPage(w http.ResponseWriter, r *http.Request, v viewer, page, title string, m *coreMatter, data any) {
	pd := pageData{Title: title, Context: contextToken(r), Viewer: v, Matter: m,
		Grants: s.grants(r.Context(), v.Token), Data: data, Message: r.URL.Query().Get("message")}
	sc, err := s.arrange(r, page, pd)
	if err != nil {
		s.c.Log.Printf("documents: page %s: %v", page, err)
		http.Error(w, "the page could not be drawn", http.StatusInternalServerError)
		return
	}
	pd.Screen = sc
	s.render(w, http.StatusOK, "screen", pd)
}

func (s *Server) arrange(r *http.Request, page string, pd pageData) (*screen, error) {
	lv, err := modulekit.LayoutViewFor(r, s.layoutClient(), page, layoutAction)
	sc := &screen{Page: page, Arranged: err == nil}
	if err != nil {
		lv = standardView(page)
	} else {
		sc.Bar, sc.Hidden, sc.Editing = lv.Bar(), lv.HiddenPanels(""), lv.Editing
	}
	for _, side := range []bool{false, true} {
		for _, p := range lv.Column("", side) {
			var buf bytes.Buffer
			if err := pages.ExecuteTemplate(&buf, page+"."+p.ID, pd); err != nil {
				return nil, err
			}
			sp := screenPanel{ID: p.ID, Title: p.Title, Buttons: lv.Buttons(p.ID), Body: template.HTML(buf.String())}
			if side {
				sc.Side = append(sc.Side, sp)
			} else {
				sc.Main = append(sc.Main, sp)
			}
		}
	}
	return sc, nil
}

// layoutForms serves the setup bar's and Customize buttons' forms. It sends the frame
// back with the form's context token, which the page keeps fresh, in place of the one
// the screen was opened with, so a change made after the first token ran out still
// lands on a working screen.
func (s *Server) layoutForms() http.Handler {
	kit := modulekit.LayoutFormHandler(s.layoutClient())
	return s.guard(false, func(w http.ResponseWriter, r *http.Request, _ viewer) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "the form could not be read", http.StatusBadRequest)
			return
		}
		if back, err := url.Parse(r.PostForm.Get("back")); err == nil && back.Path != "" {
			q := back.Query()
			q.Set(modulekit.ContextParam, r.PostForm.Get(modulekit.ContextParam))
			// The screen keeps its state (matter_id, the selected item); the last
			// action's message is not shown again after a layout change.
			q.Del("message")
			back.RawQuery = q.Encode()
			r.PostForm.Set("back", back.String())
		}
		kit.ServeHTTP(w, r)
	})
}

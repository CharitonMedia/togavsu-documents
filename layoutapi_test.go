package documents

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// fakeToken is a test-only token, made fresh for each run so no token is written in code.
func fakeToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// layoutCore is a fake core for the matter page's layout: it verifies one staff
// viewer's context token, keeps that viewer's panel order, and records each layout call.
type layoutCore struct {
	mu sync.Mutex
	// page is the layout page the core answers for; "matter" when empty.
	page    string
	module  string
	viewer  string
	order   []string
	hidden  map[string]bool
	calls   []string
	bodies  []string
	refuse  int
	problem string
	ack     bool
	side    map[string]bool
	roles   string
	keys    []string
	verify  int
}

func (f *layoutCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.module || r.Header.Get("X-Togavsu-Context-Token") != f.viewer {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"not this token"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
		if f.verify != 0 {
			w.WriteHeader(f.verify)
			_, _ = w.Write([]byte(`{"code":"internal","message":"down"}`))
			return
		}
		roles := f.roles
		if roles == "" {
			roles = "staff"
		}
		_, _ = w.Write([]byte(`{"viewer_user_id":"user-staff","roles":["` + roles + `"]}`))
		return
	}
	f.keys = append(f.keys, r.Header.Get("Idempotency-Key"))
	page := f.page
	if page == "" {
		page = "matter"
	}
	base := "/api/v1/modules/" + ID + "/layout-pages/" + page
	raw, _ := io.ReadAll(r.Body)
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.bodies = append(f.bodies, string(raw))
	if f.refuse != 0 {
		w.WriteHeader(f.refuse)
		_, _ = w.Write([]byte(f.problem))
		return
	}
	if !strings.HasPrefix(r.URL.Path, base) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"not_found","message":"no such page"}`))
		return
	}
	if parts := strings.Split(strings.TrimPrefix(r.URL.Path, base+"/panels/"), "/"); len(parts) == 2 {
		var in struct{ Past string }
		_ = json.Unmarshal(raw, &in)
		switch parts[1] {
		case modulekit.PanelHide:
			f.hidden[parts[0]] = true
		case modulekit.PanelSide:
			f.side[parts[0]] = true
		case modulekit.PanelUp:
			var out []string
			for _, id := range f.order {
				if id == parts[0] {
					continue
				}
				if id == in.Past {
					out = append(out, parts[0])
				}
				out = append(out, id)
			}
			f.order = out
		}
	}
	if f.ack && r.Method != http.MethodGet {
		_, _ = w.Write([]byte(`{"acknowledged":true}`))
		return
	}
	a := modulekit.LayoutArrangement{Page: modulekit.LayoutPageID(ID, page), Title: layoutPages[page].Title, SetupLimit: 8, CanSave: true}
	for i, id := range f.order {
		col := "main"
		if f.side[id] {
			col = "side"
		}
		a.Panels = append(a.Panels, modulekit.LayoutPanel{ID: id, Title: id, Column: col, Side: f.side[id], Hidden: f.hidden[id], Order: i})
	}
	_ = json.NewEncoder(w).Encode(a)
}

func newLayoutCore(t *testing.T) (*layoutCore, *Server) {
	t.Helper()
	var order []string
	for _, p := range layoutPages["matter"].Panels {
		order = append(order, p.ID)
	}
	fc := &layoutCore{module: fakeToken(t), viewer: fakeToken(t), order: order, hidden: map[string]bool{}, side: map[string]bool{}}
	core := httptest.NewServer(fc)
	t.Cleanup(core.Close)
	return fc, New(Config{Core: core.URL, Token: fc.module})
}

func callLayout(t *testing.T, s *Server, tok, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		r.Header.Set("X-Togavsu-Context-Token", tok)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// Each layout endpoint calls the core's matching layout call as the caller, forwards the
// body, and answers the core's arrangement.
func TestLayoutAPICallsTheCore(t *testing.T) {
	base := "/api/v1/modules/" + ID + "/layout-pages/matter"
	for _, c := range []struct {
		method, path, body, core, forwarded string
	}{
		{http.MethodGet, "/api/layouts/matter", "", "GET " + base, ""},
		{http.MethodPost, "/api/layouts/matter/panels/files/up", `{"past":"runs"}`, "POST " + base + "/panels/files/up", `"past":"runs"`},
		{http.MethodPost, "/api/layouts/matter/panels/actions/hide", "", "POST " + base + "/panels/actions/hide", `"past":""`},
		{http.MethodPost, "/api/layouts/matter/setups", `{"name":" Drafting ","default":true}`, "POST " + base + "/setups", `"default":true,"name":"Drafting"`},
		{http.MethodPost, "/api/layouts/matter/setups/setup-1/apply", "", "POST " + base + "/setups/setup-1/apply", ""},
		{http.MethodPost, "/api/layouts/matter/setups/setup-1/default", "", "POST " + base + "/setups/setup-1/default", ""},
		{http.MethodPost, "/api/layouts/matter/setups/setup-1/rename", `{"name":"Review"}`, "POST " + base + "/setups/setup-1/rename", `"name":"Review"`},
		{http.MethodPost, "/api/layouts/matter/setups/setup-1/overwrite", "", "POST " + base + "/setups/setup-1/overwrite", "{}"},
		{http.MethodDelete, "/api/layouts/matter/setups/setup-1", "", "DELETE " + base + "/setups/setup-1", ""},
		{http.MethodPost, "/api/layouts/matter/reset", `{"setup_id":"setup-2"}`, "POST " + base + "/reset", `"setup_id":"setup-2"`},
		{http.MethodPost, "/api/layouts/matter/role-layout", `{"role":"staff"}`, "POST " + base + "/role-layout", `"role":"staff"`},
	} {
		fc, s := newLayoutCore(t)
		if strings.HasSuffix(c.path, "/role-layout") {
			fc.roles = "admin"
		}
		w := callLayout(t, s, fc.viewer, c.method, c.path, c.body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
		var a modulekit.LayoutArrangement
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Page != modulekit.LayoutPageID(ID, "matter") || len(a.Panels) != len(fc.order) {
			t.Fatalf("%s %s answer: %s", c.method, c.path, w.Body.String())
		}
		if len(fc.calls) != 1 || fc.calls[0] != c.core {
			t.Fatalf("%s %s called %v", c.method, c.path, fc.calls)
		}
		if c.forwarded != "" && !strings.Contains(fc.bodies[0], c.forwarded) {
			t.Fatalf("%s %s forwarded %s", c.method, c.path, fc.bodies[0])
		}
	}
}

// A move through the endpoint changes the order the screen then draws.
func TestLayoutAPIMoveChangesTheScreen(t *testing.T) {
	fc, s := newLayoutCore(t)
	if w := callLayout(t, s, fc.viewer, http.MethodPost, "/api/layouts/matter/panels/files/up", `{"past":"runs"}`); w.Code != http.StatusOK {
		t.Fatalf("move: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodGet, "/matter?context="+fc.viewer, nil)
	sc, err := s.arrange(r, "matter", pageData{Context: fc.viewer, Matter: &coreMatter{ID: "matter-1"}, Data: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range sc.Main {
		got = append(got, p.ID)
	}
	if !sc.Arranged || !slices.Equal(got, []string{"actions", "files", "runs"}) {
		t.Fatalf("after move %v (arranged %v)", got, sc.Arranged)
	}
}

// The core's refusal comes back in the module's error shape with a fitting status and
// the core's message.
func TestLayoutAPIMapsCoreErrors(t *testing.T) {
	for _, c := range []struct {
		status    int
		code      string
		want      int
		wantCode  string
		keepsLine bool
	}{
		{http.StatusUnprocessableEntity, "validation", http.StatusUnprocessableEntity, "validation_failed", true},
		{http.StatusForbidden, "forbidden", http.StatusForbidden, "forbidden", true},
		{http.StatusNotFound, "not_found", http.StatusNotFound, "not_found", true},
		{http.StatusConflict, "layout_limit", http.StatusConflict, "layout_limit", true},
		{http.StatusConflict, "conflict", http.StatusConflict, "conflict", true},
		{http.StatusConflict, "idempotency_conflict", http.StatusConflict, "idempotency_conflict", true},
		{http.StatusForbidden, "scope_denied", http.StatusForbidden, "scope_denied", true},
		{http.StatusUnauthorized, "unauthenticated", http.StatusUnauthorized, "unauthenticated", true},
		{http.StatusInternalServerError, "", http.StatusBadGateway, "core_unavailable", false},
	} {
		fc, s := newLayoutCore(t)
		fc.refuse, fc.problem = c.status, `{"code":"`+c.code+`","message":"Sample refusal line."}`
		// The verify call is answered before refuse applies, so the viewer is checked.
		w := callLayout(t, s, fc.viewer, http.MethodPost, "/api/layouts/matter/setups", `{"name":"Sample"}`)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != c.want || body["code"] != c.wantCode {
			t.Fatalf("%s: %d %s", c.code, w.Code, w.Body.String())
		}
		if c.keepsLine && body["message"] != "Sample refusal line." {
			t.Fatalf("%s lost the core's message: %s", c.code, w.Body.String())
		}
	}
}

// An unknown page is 404 with no core call; no token is 401; a token the core won't
// verify is 401; no core address or module token says the core can't be reached; a bad
// body is 422; an acknowledged change is answered as the core answered it.
func TestLayoutAPIRefusals(t *testing.T) {
	fc, s := newLayoutCore(t)
	if w := callLayout(t, s, fc.viewer, http.MethodGet, "/api/layouts/widget", ""); w.Code != http.StatusNotFound || len(fc.calls) != 0 {
		t.Fatalf("unknown page: %d %s %v", w.Code, w.Body.String(), fc.calls)
	}
	if w := callLayout(t, s, "", http.MethodGet, "/api/layouts/matter", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := callLayout(t, s, fakeToken(t), http.MethodGet, "/api/layouts/matter", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unverified token: %d", w.Code)
	}
	if w := callLayout(t, s, fc.viewer, http.MethodPost, "/api/layouts/matter/setups", "{"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad body: %d %s", w.Code, w.Body.String())
	}
	for _, bare := range []*Server{New(Config{}), New(Config{Core: "http://127.0.0.1:1"})} {
		w := callLayout(t, bare, fakeToken(t), http.MethodGet, "/api/layouts/matter", "")
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "core_unavailable") {
			t.Fatalf("no core: %d %s", w.Code, w.Body.String())
		}
	}
	fc.ack = true
	if w := callLayout(t, s, fc.viewer, http.MethodPost, "/api/layouts/matter/reset", ""); w.Code != http.StatusOK ||
		strings.TrimSpace(w.Body.String()) != `{"acknowledged":true}` {
		t.Fatalf("acknowledged: %d %s", w.Code, w.Body.String())
	}
}

// The layout forms return to the screen with its state and the fresh context token,
// without the last action's message.
func TestLayoutFormsKeepScreenState(t *testing.T) {
	fc, s := newLayoutCore(t)
	form := "context=" + fc.viewer + "&page=matter&panel=actions&op=hide&back=" +
		"%2Fm%2Fdocuments%2Fmatter%3Fmatter_id%3Dmatter-1%26message%3DGenerated.%26context%3Dstale"
	r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.Contains(loc, "matter_id=matter-1") || !strings.Contains(loc, "context="+fc.viewer) ||
		strings.Contains(loc, "Generated") || strings.Contains(loc, "stale") {
		t.Fatalf("back: status %d, path %q, keeps matter %v, fresh context %v", w.Code, strings.SplitN(loc, "?", 2)[0],
			strings.Contains(loc, "matter_id=matter-1"), strings.Contains(loc, "context="+fc.viewer))
	}
}

// A context check the core can't answer (it is down, or fails) is the module's "can't
// reach the core", not a sign-in problem; only the core's refusal of the token is 401.
func TestLayoutAPIVerifyOutageIsNotUnauthorized(t *testing.T) {
	fc, s := newLayoutCore(t)
	fc.verify = http.StatusInternalServerError
	if w := callLayout(t, s, fc.viewer, http.MethodGet, "/api/layouts/matter", ""); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "core_unavailable") {
		t.Fatalf("core 500 on verify: %d %s", w.Code, w.Body.String())
	}
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	s = New(Config{Core: down.URL, Token: fakeToken(t)})
	if w := callLayout(t, s, fakeToken(t), http.MethodPost, "/api/layouts/matter/setups", `{"name":"Sample"}`); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "core_unavailable") {
		t.Fatalf("core unreachable on verify: %d %s", w.Code, w.Body.String())
	}
}

// The caller's Idempotency-Key goes on to the core with the layout change, and the
// OpenAPI document lists the header on every layout change.
func TestLayoutAPIPassesIdempotencyKey(t *testing.T) {
	fc, s := newLayoutCore(t)
	key := fakeToken(t)
	r := httptest.NewRequest(http.MethodPost, "/api/layouts/matter/panels/files/hide", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Togavsu-Context-Token", fc.viewer)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK || !slices.Contains(fc.keys, key) {
		t.Fatalf("key not forwarded: %d", w.Code)
	}
	doc := callLayout(t, s, fc.viewer, http.MethodGet, "/api/openapi.json", "")
	var spec struct {
		Paths map[string]map[string]struct {
			Roles      []string `json:"x-roles"`
			Parameters []struct {
				Name, In string
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(doc.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	for path, ops := range spec.Paths {
		if !strings.HasPrefix(path, Prefix+"/api/layouts/") {
			continue
		}
		for method, op := range ops {
			has := slices.ContainsFunc(op.Parameters, func(p struct{ Name, In string }) bool { return p.Name == "Idempotency-Key" && p.In == "header" })
			if has != (method != "get") {
				t.Fatalf("%s %s: Idempotency-Key listed %v", method, path, has)
			}
		}
	}
	if roles := spec.Paths[Prefix+"/api/layouts/{page}/role-layout"]["post"].Roles; !slices.Equal(roles, []string{"admin"}) {
		t.Fatalf("role-layout x-roles %v", roles)
	}
}

// Only admins set a role's starting layout; staff get the module's 404 with no core call.
func TestLayoutAPIRoleLayoutIsForAdmins(t *testing.T) {
	fc, s := newLayoutCore(t)
	if w := callLayout(t, s, fc.viewer, http.MethodPost, "/api/layouts/matter/role-layout", `{"role":"staff"}`); w.Code != http.StatusNotFound || len(fc.calls) != 0 {
		t.Fatalf("staff: %d %v", w.Code, fc.calls)
	}
}

// A layout form carrying a context token other than the one the request was checked
// with is refused, whether the other token is in the address, the header or the form.
func TestLayoutFormsRefuseMixedTokens(t *testing.T) {
	fc, s := newLayoutCore(t)
	other := fakeToken(t)
	for _, c := range []struct{ query, header, form string }{
		{fc.viewer, "", other},
		{"", fc.viewer, other},
		{fc.viewer, other, fc.viewer},
	} {
		path := "/layout/panel"
		if c.query != "" {
			path += "?context=" + c.query
		}
		form := "context=" + c.form + "&page=matter&panel=actions&op=hide&back=%2Fm%2Fdocuments%2Fmatter"
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c.header != "" {
			r.Header.Set("X-Togavsu-Context-Token", c.header)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || len(fc.calls) != 0 {
			t.Fatalf("mixed tokens: %d, core calls %v", w.Code, fc.calls)
		}
	}
}

// A layout form whose return address is not a Documents screen (another module's page,
// another site, the module's API) goes back to the Templates screen, so the verified
// token is put only on a Documents address.
func TestLayoutFormsBackStaysOnDocuments(t *testing.T) {
	for _, back := range []string{"/m/other-module/inbox", "https://example.test/m/documents/matter", "//example.test/x", "/m/documents/api/layouts/matter", "/m/documents/../other/x"} {
		fc, s := newLayoutCore(t)
		form := url.Values{"context": {fc.viewer}, "page": {"matter"}, "panel": {"actions"}, "op": {"hide"}, "back": {back}}
		r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		loc := w.Header().Get("Location")
		if path := strings.SplitN(loc, "?", 2)[0]; w.Code != http.StatusSeeOther || path != layoutHome {
			t.Fatalf("back %d: status %d, path %q, want %q", len(back), w.Code, path, layoutHome)
		}
	}
}

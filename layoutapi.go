package documents

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Agent endpoints for screen layouts. Each one does what a setup bar or Customize button
// does on a screen, as JSON under /api/layouts/: the module asks the core as the caller
// (their context token) and answers the core's arrangement. Only the pages the manifest
// declares under layout_pages are accepted.

// Bodies of the layout endpoints.
type layoutPanelInput struct {
	Past string `json:"past"`
}

type layoutSetupInput struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type layoutNameInput struct {
	Name string `json:"name"`
}

type layoutResetInput struct {
	SetupID string `json:"setup_id"`
}

type layoutRoleInput struct {
	Role string `json:"role"`
}

// layoutCall makes one layout call to the core for the caller. A call with a body reads
// it with bind, so a bad body is the module's usual validation error.
type layoutCall func(c modulekit.LayoutClient, ctx context.Context, tok, page string, r *http.Request) (modulekit.LayoutArrangement, error)

func setupOf(r *http.Request) modulekit.ID { return modulekit.ID(r.PathValue("setup_id")) }

// layoutRoutes are the layout endpoints, listed in routes() and openapi.json.
func (s *Server) layoutRoutes() []route {
	type c = modulekit.LayoutClient
	type a = modulekit.LayoutArrangement
	type ctx = context.Context
	return []route{
		{Method: "GET", Path: "/api/layouts/{page}", Op: "getLayout", Summary: "A person's arrangement of one documents screen: panels in order, saved setups and Reset choices",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, _ *http.Request) (a, error) { return lc.Arrangement(cx, tok, page) })},
		{Method: "POST", Path: "/api/layouts/{page}/panels/{panel}/{op}", Op: "changeLayoutPanel", In: layoutPanelInput{}, Summary: "Hide, show or move one panel: op is hide, show, up, down, side or main; past is the shown panel to move past",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				var in layoutPanelInput
				if err := bind(r, &in); err != nil {
					return a{}, err
				}
				return lc.PanelOp(cx, tok, page, r.PathValue("panel"), r.PathValue("op"), in.Past)
			})},
		{Method: "POST", Path: "/api/layouts/{page}/setups", Op: "saveLayoutSetup", In: layoutSetupInput{}, Require: []string{"name"}, Summary: "Save the current arrangement as a named setup; default true makes it the default",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				var in layoutSetupInput
				if err := bind(r, &in); err != nil {
					return a{}, err
				}
				return lc.SaveSetup(cx, tok, page, strings.TrimSpace(in.Name), in.Default)
			})},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/apply", Op: "applyLayoutSetup", Summary: "Open a saved setup, or the standard layout",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				return lc.ApplySetup(cx, tok, page, setupOf(r))
			})},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/default", Op: "defaultLayoutSetup", Summary: "Make a saved setup the default and open it",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				return lc.DefaultSetup(cx, tok, page, setupOf(r))
			})},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/rename", Op: "renameLayoutSetup", In: layoutNameInput{}, Require: []string{"name"}, Summary: "Rename a saved setup",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				var in layoutNameInput
				if err := bind(r, &in); err != nil {
					return a{}, err
				}
				return lc.RenameSetup(cx, tok, page, strings.TrimSpace(in.Name), setupOf(r))
			})},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/overwrite", Op: "overwriteLayoutSetup", Summary: "Replace a saved setup with the current arrangement",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				return lc.OverwriteSetup(cx, tok, page, setupOf(r))
			})},
		{Method: "DELETE", Path: "/api/layouts/{page}/setups/{setup_id}", Op: "deleteLayoutSetup", Summary: "Delete a saved setup",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				return lc.DeleteSetup(cx, tok, page, setupOf(r))
			})},
		{Method: "POST", Path: "/api/layouts/{page}/reset", Op: "resetLayout", In: layoutResetInput{}, Summary: "Open a Reset choice by setup_id; with none, the default setup, else the standard layout",
			handler: s.layoutAPI(func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				var in layoutResetInput
				if err := bind(r, &in); err != nil {
					return a{}, err
				}
				return lc.Reset(cx, tok, page, modulekit.ID(in.SetupID))
			})},
		{Method: "POST", Path: "/api/layouts/{page}/role-layout", Op: "setLayoutRole", In: layoutRoleInput{}, Require: []string{"role"}, Summary: "Make the current arrangement the starting layout for a role (admins only)", Admin: true,
			handler: s.layoutAPIFor(true, func(lc c, cx ctx, tok, page string, r *http.Request) (a, error) {
				var in layoutRoleInput
				if err := bind(r, &in); err != nil {
					return a{}, err
				}
				return lc.SetRoleLayout(cx, tok, page, in.Role)
			})},
	}
}

// layoutAPI answers one layout endpoint: no context token is 401, no core address or
// module token is the module's "can't reach the core", a page the manifest doesn't
// declare is 404, then the viewer is checked as on every endpoint and the call made.
func (s *Server) layoutAPI(call layoutCall) http.HandlerFunc { return s.layoutAPIFor(false, call) }

// layoutAPIFor is layoutAPI for an endpoint only admins use when admin is set: setting a
// role's starting layout. Others get the module's 404, as on every admin endpoint; the
// core checks again.
func (s *Server) layoutAPIFor(admin bool, call layoutCall) http.HandlerFunc {
	guarded := s.guard(admin, func(w http.ResponseWriter, r *http.Request, v viewer) {
		ctx := r.Context()
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			ctx = context.WithValue(ctx, idempotencyKey{}, key)
		}
		arr, err := call(s.layoutClient(), ctx, v.Token, r.PathValue("page"), r)
		if err != nil {
			s.fail(w, r, layoutRefusal(err))
			return
		}
		// A token with layouts:write and not layouts:read gets {"acknowledged": true} from
		// the core, which reads as an arrangement with no page; answer it as the core did.
		if arr.Page == "" {
			writeJSON(w, http.StatusOK, map[string]bool{"acknowledged": true})
			return
		}
		writeJSON(w, http.StatusOK, arr)
	})
	return func(w http.ResponseWriter, r *http.Request) {
		if contextToken(r) == "" {
			s.fail(w, r, errNoViewer)
			return
		}
		if s.c.Core == "" || s.c.Token == "" {
			s.fail(w, r, errors.New("documents: layout: no core address or module token"))
			return
		}
		if _, ok := layoutPages[r.PathValue("page")]; !ok {
			s.fail(w, r, notFound())
			return
		}
		guarded(w, r)
	}
}

// layoutRefusal is the core's refusal of a layout call as the module's error, with a
// fitting status and the core's message.
func layoutRefusal(err error) error {
	code := modulekit.Code(err)
	status := map[string]int{"validation": http.StatusUnprocessableEntity, "unauthenticated": http.StatusUnauthorized,
		"forbidden": http.StatusForbidden, "scope_denied": http.StatusForbidden, "not_found": http.StatusNotFound,
		"layout_limit": http.StatusConflict, "conflict": http.StatusConflict, "idempotency_conflict": http.StatusConflict}[code]
	if status == zero {
		return err
	}
	if code == "validation" {
		code = "validation_failed"
	}
	return &inputError{Status: status, Code: code, Msg: layoutMessage(err)}
}

// layoutMessage is the core's message in a layout refusal: the innermost error of the
// chain is the core's problem, written "code: message".
func layoutMessage(err error) string {
	inner := err
	for u := errors.Unwrap(inner); u != nil; u = errors.Unwrap(inner) {
		inner = u
	}
	msg := strings.TrimSpace(strings.TrimPrefix(inner.Error(), modulekit.Code(err)+":"))
	if msg == "" {
		return "Togavsu refused the layout change (" + modulekit.Code(err) + ")"
	}
	return msg
}

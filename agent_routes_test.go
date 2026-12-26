package documents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// The core's /mcp dispatcher lists each operation of a module's /api/openapi.json as a
// tool, and reads the document's paths as under /m/{module}: it prepends that prefix
// itself when it calls the tool (core: internal/core/mcp_modules.go, moduleTool's
// "Path ... under /m/{module}" and the call target "/m/" + module + path), and the
// core's frame strips that one prefix before the request reaches the module (core:
// internal/modules/replace.go, the /m/{id} proxy). A document path that already
// carried the prefix is therefore doubled, and the module's mux answers a bare 404
// instead of the endpoint. The repair report (M12) found exactly that on six agent
// reads: listAttorneys, listDrafts, listHeldFiles, listLibrary, listWidgetDrafts and
// searchTemplates.
//
// These tests walk documented operations through that chain — document, core target,
// frame strip, module mux — without a core or a database: a call with no context
// token reaches the module's own guard, which answers 401 JSON. A bare 404 (the mux's
// "404 page not found") means the document's path resolves to no route, which is the
// defect these tests pin.

// agentReads are the six reads the repair report found returning bare 404s.
var agentReads = []struct {
	op, method, path string
}{
	{"listAttorneys", http.MethodGet, "/api/attorneys"},
	{"listDrafts", http.MethodGet, "/api/drafts"},
	{"listHeldFiles", http.MethodGet, "/api/release"},
	{"listLibrary", http.MethodGet, "/api/library"},
	{"listWidgetDrafts", http.MethodGet, "/api/widget/drafts"},
	{"searchTemplates", http.MethodGet, "/api/search"},
}

// openapiDocument is the module's OpenAPI document as the core reads it: the core
// fetches /m/documents/api/openapi.json, the frame strips the prefix, and the mux
// serves /api/openapi.json.
func openapiDocument(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi: %d %s", rec.Code, rec.Body)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("openapi document: %v", err)
	}
	return doc
}

// dispatchOnce sends one documented operation the way the core's dispatcher sends a
// tool call: the target is the frame prefix plus the document's path, and the frame
// strips that one prefix (strings.TrimPrefix, as the core's proxy does) before the
// module's mux sees the request. It returns the answer the module gives.
func dispatchOnce(t *testing.T, h http.Handler, method, docPath string) *httptest.ResponseRecorder {
	t.Helper()
	target := Prefix + docPath
	served := strings.TrimPrefix(target, Prefix)
	if served == target {
		t.Fatalf("the frame stripped nothing from %s", target)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, served, nil))
	return rec
}

// wantGuarded refuses a bare 404 and demands the module's own answer to a call with
// no context token: 401 JSON naming the missing sign-in.
func wantGuarded(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code == http.StatusNotFound {
		t.Errorf("%s: bare 404 — the document's path resolves to no route", what)
		return
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("%s: %d %s, want 401", what, rec.Code, rec.Body)
		return
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Errorf("%s: not JSON: %s", what, rec.Body)
		return
	}
	if body["code"] != "unauthenticated" {
		t.Errorf("%s: code %v, want unauthenticated", what, body["code"])
	}
}

// The six reads the repair report named are each in the document at their route, and
// each dispatches through the core's chain to the module's guard, never to a bare 404.
func TestAgentReadsDispatchThroughTheCore(t *testing.T) {
	h := New(Config{}).Handler()
	doc := openapiDocument(t, h)
	paths, _ := doc["paths"].(map[string]any)
	if paths == nil {
		t.Fatal("the document lists no paths")
	}
	for _, read := range agentReads {
		what := read.op + " (" + read.method + " " + read.path + ")"
		item, ok := paths[read.path].(map[string]any)
		if !ok {
			t.Errorf("%s: the document has no %s", what, read.path)
			continue
		}
		op, ok := item[strings.ToLower(read.method)].(map[string]any)
		if !ok {
			t.Errorf("%s: the document has no %s on %s", what, strings.ToLower(read.method), read.path)
			continue
		}
		if id, _ := op["operationId"].(string); id != read.op {
			t.Errorf("%s: operationId %q", what, id)
		}
		wantGuarded(t, what, dispatchOnce(t, h, read.method, read.path))
	}
}

// Every documented operation dispatches through the core's chain the same way: the
// module's guard answers, never the mux's bare 404.
func TestEveryDocumentedOperationDispatchesOnce(t *testing.T) {
	h := New(Config{}).Handler()
	doc := openapiDocument(t, h)
	paths, _ := doc["paths"].(map[string]any)
	if paths == nil {
		t.Fatal("the document lists no paths")
	}
	var walked []string
	for path, item := range paths {
		ops, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for method, raw := range ops {
			if _, ok := raw.(map[string]any); !ok {
				continue // not an operation (a shared parameter, say)
			}
			walked = append(walked, strings.ToUpper(method)+" "+path)
			wantGuarded(t, strings.ToUpper(method)+" "+path, dispatchOnce(t, h, strings.ToUpper(method), path))
		}
	}
	sort.Strings(walked)
	if len(walked) == 0 {
		t.Fatal("the document lists no operations")
	}
	t.Logf("dispatched %d operations", len(walked))
}

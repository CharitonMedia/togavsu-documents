package documents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// openapiDoc fetches the module's OpenAPI document from the openapi handler.
func openapiDoc(t *testing.T, s *Server) map[string]map[string]map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	s.openapi(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi: %d", rec.Code)
	}
	var doc struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Paths
}

// Every JSON endpoint is in the OpenAPI document with a unique operationId and a
// summary, so the core can offer each one to an agent as a tool. Query parameters an
// endpoint reads are declared, and every POST, PUT and PATCH declares a body.
func TestOpenAPIListsEveryEndpoint(t *testing.T) {
	s := &Server{}
	paths := openapiDoc(t, s)
	seen := map[string]string{}
	listed := 0
	for _, rt := range s.routes() {
		if rt.Page || rt.Path == "/api/openapi.json" || rt.Path == "/api/{$}" {
			continue
		}
		if !strings.HasPrefix(rt.Path, "/api/") {
			t.Errorf("%s %s: a JSON endpoint outside /api/", rt.Method, rt.Path)
			continue
		}
		listed++
		key := rt.Method + " " + rt.Path
		op, ok := paths[rt.Path][strings.ToLower(rt.Method)]
		if !ok {
			t.Errorf("OpenAPI lacks %s", key)
			continue
		}
		id, _ := op["operationId"].(string)
		if id == "" {
			t.Errorf("%s: no operationId", key)
		} else if other, dup := seen[id]; dup {
			t.Errorf("%s: operationId %q is also on %s", key, id, other)
		} else {
			seen[id] = key
		}
		if sum, _ := op["summary"].(string); strings.TrimSpace(sum) == "" {
			t.Errorf("%s: no summary", key)
		}
		declared := map[string]bool{}
		params, _ := op["parameters"].([]any)
		for _, p := range params {
			pm := p.(map[string]any)
			declared[pm["in"].(string)+":"+pm["name"].(string)] = true
		}
		for _, m := range pathParam.FindAllStringSubmatch(rt.Path, -1) {
			if !declared["path:"+m[firstGroup]] {
				t.Errorf("%s: path parameter %s not declared", key, m[firstGroup])
			}
		}
		for _, q := range rt.Query {
			if !declared["query:"+q] {
				t.Errorf("%s: query parameter %s not declared", key, q)
			}
		}
		body, ok := op["requestBody"].(map[string]any)
		if ok != hasBody(rt.Method) {
			t.Errorf("%s: requestBody declared = %v", key, ok)
		}
		if ok {
			checkBody(t, key, rt, body)
		}
	}
	ops := 0
	for _, methods := range paths {
		ops += len(methods)
	}
	if ops != listed {
		t.Errorf("OpenAPI has %d operations, routes have %d JSON endpoints", ops, listed)
	}
}

// The document's paths are module-relative and its servers name the frame: the core's
// dispatcher prepends /m/{module} to a document path itself, so a path that already
// carried the prefix would be doubled and the module's mux would answer a bare 404.
func TestOpenAPIPathsAreModuleRelative(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.openapi(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi: %d", rec.Code)
	}
	var doc struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != Prefix {
		t.Errorf("servers = %+v, want one entry at %s", doc.Servers, Prefix)
	}
	for p := range doc.Paths {
		if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, Prefix) {
			t.Errorf("path %s is not module-relative under /api/", p)
		}
	}
}

// checkBody checks a declared body: each field the endpoint requires is a field of its
// type, and an upload takes a multipart file.
func checkBody(t *testing.T, key string, rt route, body map[string]any) {
	t.Helper()
	content, _ := body["content"].(map[string]any)
	js, _ := content["application/json"].(map[string]any)
	schema, _ := js["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if rt.In != nil && len(props) == zero {
		t.Errorf("%s: the body type has no fields", key)
	}
	for _, f := range rt.Require {
		if _, ok := props[f]; !ok {
			t.Errorf("%s: required field %s is not a body field", key, f)
		}
	}
	if rt.Upload {
		mp, _ := content["multipart/form-data"].(map[string]any)
		ms, _ := mp["schema"].(map[string]any)
		mprops, _ := ms["properties"].(map[string]any)
		if mprops["file"] == nil {
			t.Errorf("%s: an upload without a multipart file field", key)
		}
	}
}

var formTag = regexp.MustCompile(`(?is)<form\b[^>]*>`)
var formAction = regexp.MustCompile(`(?i)\baction="([^"]*)"`)
var formMethod = regexp.MustCompile(`(?i)\bmethod="([^"]*)"`)

// A form that changes something posts to a JSON endpoint under /api/, never to a
// page-only route, so whatever a person does on a screen an agent can do too.
func TestPageFormsPostToAPI(t *testing.T) {
	files, err := filepath.Glob("pages/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no page templates: %v", err)
	}
	posts := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range formTag.FindAllString(string(b), -1) {
			m := formMethod.FindStringSubmatch(tag)
			if m == nil || !strings.EqualFold(m[firstGroup], "post") {
				continue
			}
			posts++
			a := formAction.FindStringSubmatch(tag)
			if a == nil {
				t.Errorf("%s: a post form with no action: %s", f, tag)
				continue
			}
			action := a[firstGroup]
			if !strings.HasPrefix(action, "{{prefix}}/api/") && action != "{{prefix}}{{.Action}}" {
				t.Errorf("%s: a post form outside /api/: %s", f, action)
			}
		}
	}
	if posts == 0 {
		t.Fatal("found no post forms")
	}
}

func TestCreatedResponseContract(t *testing.T) {
	paths := openapiDoc(t, &Server{})
	for _, p := range []string{"/api/templates", "/api/matters/{matter_id}/generate"} {
		if r, ok := paths[p]["post"]["responses"].(map[string]any); !ok || r["201"] == nil || r["200"] != nil {
			t.Fatalf("%s: %v", p, r)
		}
	}
}

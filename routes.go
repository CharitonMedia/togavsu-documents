package documents

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// route is one page or JSON endpoint. Every JSON endpoint is listed in the module's
// OpenAPI document at /api/openapi.json, so an agent reaches what a person reaches.
type route struct {
	Method  string
	Path    string
	Op      string   // operationId: unique, stable, and the name an agent's tool is built from
	Query   []string // query parameters the endpoint reads
	In      any      // the body's Go type: its json fields are the body's fields
	Require []string // body fields the endpoint refuses to run without
	Upload  bool     // the body may carry a DOCX in the multipart "file" field
	Summary string
	Admin   bool
	Page    bool
	h       func(http.ResponseWriter, *http.Request, viewer)
	handler http.HandlerFunc
}

func (s *Server) routes() []route {
	rs := []route{
		// Pages.
		{Method: "GET", Path: "/templates", Summary: "Templates tab", Page: true, h: s.templatesPage},
		{Method: "GET", Path: "/templates/new", Summary: "New template form", Page: true, h: s.newTemplatePage},
		{Method: "GET", Path: "/templates/{id}", Summary: "Template page", Page: true, h: s.templatePage},
		{Method: "GET", Path: "/templates/{id}/test", Summary: "Test with matter: pick a matter and answers", Page: true, h: s.testPage},
		{Method: "GET", Path: "/components/{id}", Summary: "Component page", Page: true, h: s.componentPage},
		{Method: "GET", Path: "/packages/{id}", Summary: "Package page", Page: true, h: s.packagePage},
		{Method: "GET", Path: "/drafts", Summary: "Drafts tab", Page: true, h: s.draftsPage},
		{Method: "GET", Path: "/widget/drafts", Summary: "Drafts widget", Page: true, h: s.widgetPage},
		{Method: "GET", Path: "/matter", Summary: "Matter tab", Page: true, h: s.matterPage},
		{Method: "GET", Path: "/matter/new", Summary: "New from template: pick and assemble", Page: true, h: s.assemblePage},
		{Method: "GET", Path: "/matter/download", Summary: "Download files as zip", Page: true, h: s.downloadPage},
		{Method: "GET", Path: "/matter/versions", Summary: "Version tools: pick a file", Page: true, h: s.versionsPickPage},
		{Method: "GET", Path: "/matter/recent", Summary: "Recently generated panel", Page: true, h: s.recentPage},
		{Method: "GET", Path: "/files/{file_id}", Summary: "Version tools for one file", Page: true, h: s.fileVersionsPage},
		{Method: "GET", Path: "/files/{file_id}/compare", Summary: "Compare two versions", Page: true, h: s.comparePage},
		{Method: "GET", Path: "/quick/new", Summary: "Quick-create: pick a matter", Page: true, h: s.quickPage},
		{Method: "GET", Path: "/search", Summary: "Template search", Page: true, h: s.searchPage},
		{Method: "GET", Path: "/attorneys", Summary: "Attorney profiles", Admin: true, Page: true, h: s.attorneysPage},
		{Method: "GET", Path: "/release", Summary: "Release trashed files", Admin: true, Page: true, h: s.releasePage},

		// Library.
		{Method: "GET", Path: "/api/library", Op: "listLibrary", Query: []string{"q", "practice_area_id", "doc_class", "status"}, Summary: "List templates, packages and components (q, practice_area_id, doc_class, status)", h: s.listLibrary},
		{Method: "GET", Path: "/api/search", Op: "searchTemplates", Query: []string{"q"}, Summary: "Search active templates by name, topics or description (q)", h: s.searchAPI},
		{Method: "POST", Path: "/api/templates", Op: "createTemplate", In: templateInput{}, Upload: true, Summary: "Create a template: mode upload (multipart file), blank, or from_file (file_id)", h: s.createTemplate},
		{Method: "GET", Path: "/api/templates/{id}", Op: "getTemplate", Summary: "Get a template with its body's versions, newest first", h: s.getTemplate},
		{Method: "PATCH", Path: "/api/templates/{id}", Op: "updateTemplate", In: templateInput{}, Summary: "Edit template metadata; adds no file version", h: s.updateTemplate},
		{Method: "POST", Path: "/api/templates/{id}", Op: "updateTemplateForm", In: templateInput{}, Summary: "Edit template metadata (form post)", h: s.updateTemplate},
		{Method: "POST", Path: "/api/templates/{id}/archive", Op: "archiveTemplate", Summary: "Archive a template", h: s.setStatus("templates", statusArchived)},
		{Method: "POST", Path: "/api/templates/{id}/unarchive", Op: "unarchiveTemplate", Summary: "Unarchive a template", h: s.setStatus("templates", statusActive)},
		{Method: "GET", Path: "/api/templates/{id}/check", Op: "checkTemplate", Summary: "Check template: names, blocks and where each one is, slots and problems", h: s.checkTemplateHandler},
		{Method: "POST", Path: "/api/templates/{id}/slots", Op: "saveTemplateSlots", In: slotsInput{}, Require: []string{"slots"}, Summary: "Save slot mappings (slots.<name>=component id); every slot must be mapped", h: s.saveSlots},
		{Method: "GET", Path: "/api/templates/{id}/questions", Op: "getTemplateQuestions", Summary: "The template's questions", h: s.getQuestions("templates")},
		{Method: "POST", Path: "/api/templates/{id}/questions", Op: "saveTemplateQuestions", In: questionsInput{}, Summary: "Replace the template's questions: JSON {questions: [{name, type, label, help, required, options, when, fields}]} or the page's q.<n>.<part> rows", h: s.saveQuestions("templates")},
		{Method: "POST", Path: "/api/templates/{id}/test", Op: "testTemplate", In: runInput{}, Require: []string{"matter_id"}, Summary: "Test with matter: fill the template on matter_id (values.<token>, answers) and return a preview DOCX that is filed nowhere", h: s.previewAPI},
		{Method: "POST", Path: "/api/components", Op: "createComponent", In: componentInput{}, Require: []string{"name", "category"}, Upload: true, Summary: "Create a component: mode upload (multipart file), blank, or from_file (file_id)", h: s.createComponent},
		{Method: "GET", Path: "/api/components/{id}", Op: "getComponent", Summary: "Get a component", h: s.getComponent},
		{Method: "PATCH", Path: "/api/components/{id}", Op: "updateComponent", In: componentInput{}, Summary: "Edit a component", h: s.updateComponent},
		{Method: "POST", Path: "/api/components/{id}", Op: "updateComponentForm", In: componentInput{}, Summary: "Edit a component (form post)", h: s.updateComponent},
		{Method: "POST", Path: "/api/components/{id}/archive", Op: "archiveComponent", Summary: "Archive a component", h: s.setStatus("components", statusArchived)},
		{Method: "POST", Path: "/api/components/{id}/unarchive", Op: "unarchiveComponent", Summary: "Unarchive a component", h: s.setStatus("components", statusActive)},
		{Method: "POST", Path: "/api/packages", Op: "createPackage", In: packageInput{}, Require: []string{"name", "template_ids"}, Summary: "Create a package: an ordered list of templates", h: s.createPackage},
		{Method: "GET", Path: "/api/packages/{id}", Op: "getPackage", Summary: "Get a package", h: s.getPackage},
		{Method: "PATCH", Path: "/api/packages/{id}", Op: "updatePackage", In: packageInput{}, Summary: "Edit a package", h: s.updatePackage},
		{Method: "POST", Path: "/api/packages/{id}", Op: "updatePackageForm", In: packageInput{}, Summary: "Edit a package (form post)", h: s.updatePackage},
		{Method: "POST", Path: "/api/packages/{id}/archive", Op: "archivePackage", Summary: "Archive a package", h: s.setStatus("packages", statusArchived)},
		{Method: "POST", Path: "/api/packages/{id}/unarchive", Op: "unarchivePackage", Summary: "Unarchive a package", h: s.setStatus("packages", statusActive)},
		{Method: "GET", Path: "/api/packages/{id}/questions", Op: "getPackageQuestions", Summary: "The package's own questions", h: s.getQuestions("packages")},
		{Method: "POST", Path: "/api/packages/{id}/questions", Op: "savePackageQuestions", In: questionsInput{}, Summary: "Replace the package's own questions (same body as a template's)", h: s.saveQuestions("packages")},

		// Generate.
		{Method: "GET", Path: "/api/matters/{matter_id}/pickers", Op: "listMatterPickers", Summary: "Active templates and packages for the matter's practice area", h: s.pickersAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/assemble", Op: "assembleOnMatter", Query: []string{"template_id", "package_id", "client_contact_id", "served_party_id", "document_title", "filing_date"}, Summary: "Resolve every token of a template or package on the matter", h: s.assembleAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/generate", Op: "generateOnMatter", In: runInput{}, Summary: "Generate drafts from a template or package (values.<token> for typed values; answers, never stored, for questions)", h: s.generateAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/runs", Op: "listMatterRuns", Summary: "The matter's generation runs, newest first", h: s.runsAPI},
		{Method: "POST", Path: "/api/runs/{id}/retry-pdf", Op: "retryRunPDF", Summary: "Retry the PDFs of a pdf_failed run", h: s.retryPDF},

		// Drafts.
		{Method: "GET", Path: "/api/drafts", Op: "listDrafts", Query: []string{"status", "matter_id"}, Summary: "Generated files by status (draft or final), filtered by matter_id", h: s.draftsAPI},
		{Method: "GET", Path: "/api/widget/drafts", Op: "listWidgetDrafts", Summary: "The widget's drafts: top eight of the last drafts_window_days", h: s.widgetAPI},
		{Method: "POST", Path: "/api/drafts/{file_id}/status", Op: "setDraftStatus", In: statusInput{}, Require: []string{"status"}, Summary: "Mark a generated file final or draft", h: s.setDraftStatus},

		// Zips.
		{Method: "POST", Path: "/api/matters/{matter_id}/zip", Op: "downloadMatterZip", In: zipInput{}, Summary: "Download the matter's files as one zip (scope, folder_id, file_ids, status, category_id, versions, with_markdown, layout, quarantine)", h: s.zipDownload},
		{Method: "GET", Path: "/api/matters/{matter_id}/zips", Op: "listMatterZips", Summary: "The matter's zip manifests, newest first", h: s.bulksAPI},

		// Version tools.
		{Method: "GET", Path: "/api/files/{file_id}/versions", Op: "listFileVersions", Summary: "A file's versions with notes and labels", h: s.versionsAPI},
		{Method: "POST", Path: "/api/files/{file_id}/versions/{number}/note", Op: "saveVersionNote", In: noteInput{}, Summary: "Save a version's note and label", h: s.saveNote},
		{Method: "GET", Path: "/api/files/{file_id}/compare", Op: "compareVersions", Query: []string{"a", "b"}, Summary: "Line diff of two versions' Markdown copies (a, b)", h: s.compareAPI},
		{Method: "POST", Path: "/api/files/{file_id}/versions/{number}/copy", Op: "copyVersion", Summary: "Copy a version as a new file on the matter", h: s.copyVersion},

		// Admin.
		{Method: "GET", Path: "/api/attorneys", Op: "listAttorneys", Summary: "Attorney profiles", Admin: true, h: s.attorneysAPI},
		{Method: "POST", Path: "/api/attorneys/{user_id}", Op: "saveAttorney", In: attorneyInput{}, Summary: "Save an attorney profile; every field is saved, so a field left out is saved empty", Admin: true, h: s.saveAttorney},
		{Method: "GET", Path: "/api/release", Op: "listHeldFiles", Summary: "Trashed files the module holds", Admin: true, h: s.heldAPI},
		{Method: "POST", Path: "/api/release/{file_id}", Op: "releaseFile", In: releaseInput{}, Summary: "Release a trashed file so the core can purge it (confirm_name for a template or component body)", Admin: true, h: s.release},
	}
	for i := range rs {
		rs[i].handler = s.guard(rs[i].Admin, rs[i].h)
	}
	rs = append(rs, s.layoutRoutes()...)
	rs = append(rs, route{Method: "GET", Path: "/api/openapi.json", Summary: "This document", handler: s.openapi},
		route{Method: "GET", Path: "/api/{$}", Summary: "API index", handler: s.openapi})
	return rs
}

var pathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

// hasBody reports whether a method takes a request body.
func hasBody(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch
}

// openapi describes every JSON endpoint. Each takes the context token in the
// X-Togavsu-Context-Token header (or ?context=) and answers JSON.
//
// The paths are module-relative, under the /m/documents frame the core serves the
// module at: the core's dispatcher lists each operation as an /mcp tool and prepends
// /m/{module} to the document's path itself, then its frame strips that one prefix
// before the call reaches the module. A path that already carried the prefix would
// be doubled, and the module's mux would answer a bare 404 instead of the endpoint.
// The servers entry keeps the document readable on its own: the full address of an
// operation is servers[0].url + the path.
func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	paths := map[string]map[string]any{}
	for _, rt := range s.routes() {
		if rt.Page || !strings.HasPrefix(rt.Path, "/api/") || rt.Path == "/api/{$}" || rt.Path == "/api/openapi.json" {
			continue
		}
		p := rt.Path
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		var params []map[string]any
		for _, m := range pathParam.FindAllStringSubmatch(rt.Path, -1) {
			params = append(params, map[string]any{"name": m[firstGroup], "in": "path", "required": true, "schema": map[string]string{"type": "string"}})
		}
		for _, q := range rt.Query {
			params = append(params, map[string]any{"name": q, "in": "query", "required": false, "schema": map[string]string{"type": "string"}})
		}
		if strings.HasPrefix(rt.Path, "/api/layouts/") && rt.Method != http.MethodGet {
			// The core makes a layout change once per key; a retry with the same key gets
			// the first answer back.
			params = append(params, map[string]any{"name": "Idempotency-Key", "in": "header", "required": false, "schema": map[string]string{"type": "string"},
				"description": "Sent on to the core: a retry with the same key makes the change once"})
		}
		op := map[string]any{"operationId": rt.Op, "summary": rt.Summary, "responses": map[string]any{"200": map[string]string{"description": "JSON"}}}
		if rt.Op == "createTemplate" || rt.Op == "generateOnMatter" {
			op["responses"] = map[string]any{"201": map[string]string{"description": "Created"}}
		}
		if hasBody(rt.Method) {
			op["requestBody"] = requestBody(rt)
		}
		if params != nil {
			op["parameters"] = params
		}
		if rt.Admin {
			op["x-roles"] = []string{"admin"}
		} else {
			op["x-roles"] = []string{"admin", "attorney", "staff"}
		}
		paths[p][strings.ToLower(rt.Method)] = op
	}
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	writeJSON(w, http.StatusOK, map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]string{"title": "Togavsu Documents and templates", "version": Version},
		"servers": []map[string]string{{"url": Prefix}},
		"components": map[string]any{"securitySchemes": map[string]any{"context": map[string]string{
			"type": "apiKey", "in": "header", "name": "X-Togavsu-Context-Token"}}},
		"security": []map[string][]string{{"context": {}}},
		"paths":    paths,
	})
}

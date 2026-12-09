package documents

import (
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A small browser for page tests: it reads each form on a rendered page the way a
// browser would submit it, so a test can post exactly the fields the page carries.

// pageForm is one <form> on a page.
type pageForm struct {
	Action string
	Method string
	Fields url.Values
	// Rows are the forms kit's repeating-row templates in the form, by group name,
	// for Add.
	Rows map[string]string
	// Required lists the inputs marked required.
	Required []string
	body     string
}

var (
	formRe     = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	attrRe     = regexp.MustCompile(`([a-zA-Z_:][-a-zA-Z0-9_:.]*)(?:="([^"]*)")?`)
	inputRe    = regexp.MustCompile(`<input\b([^>]*)>`)
	selectRe   = regexp.MustCompile(`(?s)<select\b([^>]*)>(.*?)</select>`)
	optionRe   = regexp.MustCompile(`(?s)<option\b([^>]*)>(.*?)</option>`)
	textareaRe = regexp.MustCompile(`(?s)<textarea\b([^>]*)>(.*?)</textarea>`)
	rowTplRe   = regexp.MustCompile(`(?s)<div class="tv-repeating" data-field="([^"]*)" data-name="([^"]*)">.*?<template class="tv-repeat-template">(.*?)</template>`)
	anyTplRe   = regexp.MustCompile(`(?s)<template\b.*?</template>`)
)

func attrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range attrRe.FindAllStringSubmatch(s, -1) {
		out[m[1]] = html.UnescapeString(m[2])
	}
	return out
}

// pageForms parses every form on a page.
func pageForms(t testing.TB, page string) []pageForm {
	t.Helper()
	var out []pageForm
	for _, m := range formRe.FindAllStringSubmatch(page, -1) {
		a := attrs(m[1])
		f := pageForm{Action: a["action"], Method: strings.ToUpper(a["method"]), Fields: url.Values{}, Rows: map[string]string{}, body: m[2]}
		if f.Method == "" {
			f.Method = "GET"
		}
		for _, r := range rowTplRe.FindAllStringSubmatch(m[2], -1) {
			f.Rows[r[2]] = r[3]
		}
		// A <template> holds the row Add copies; a browser doesn't submit it.
		body := anyTplRe.ReplaceAllString(m[2], "")
		readFields(body, f.Fields, &f.Required)
		out = append(out, f)
	}
	return out
}

func readFields(body string, into url.Values, required *[]string) {
	for _, m := range inputRe.FindAllStringSubmatch(body, -1) {
		a := attrs(m[1])
		name := a["name"]
		if name == "" {
			continue
		}
		if _, ok := a["required"]; ok && required != nil {
			*required = append(*required, name)
		}
		switch a["type"] {
		case "submit", "button", "file":
			continue
		case "checkbox", "radio":
			if _, ok := a["checked"]; !ok {
				continue
			}
			if a["value"] == "" {
				a["value"] = "on"
			}
		}
		into.Add(name, a["value"])
	}
	for _, m := range selectRe.FindAllStringSubmatch(body, -1) {
		a := attrs(m[1])
		if a["name"] == "" {
			continue
		}
		first, chosen := "", ""
		have := false
		for i, o := range optionRe.FindAllStringSubmatch(m[2], -1) {
			oa := attrs(o[1])
			v, ok := oa["value"]
			if !ok {
				v = html.UnescapeString(strings.TrimSpace(o[2]))
			}
			if i == 0 {
				first = v
			}
			if _, sel := oa["selected"]; sel {
				chosen, have = v, true
			}
		}
		if !have {
			chosen = first
		}
		into.Add(a["name"], chosen)
	}
	for _, m := range textareaRe.FindAllStringSubmatch(body, -1) {
		a := attrs(m[1])
		if a["name"] != "" {
			into.Add(a["name"], html.UnescapeString(m[2]))
		}
	}
}

// formTo finds the one form posting to an action ending in suffix.
func formTo(t testing.TB, page, suffix string) pageForm {
	t.Helper()
	var found []pageForm
	for _, f := range pageForms(t, page) {
		if strings.HasSuffix(strings.SplitN(f.Action, "?", 2)[0], suffix) {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d forms post to %s", len(found), suffix)
	}
	return found[0]
}

// addRow does what the forms kit's Add button does: copies the group's row template
// with the next index and adds its fields.
func (f *pageForm) addRow(t testing.TB, group string) int {
	t.Helper()
	tpl, ok := f.Rows[group]
	if !ok {
		t.Fatalf("no repeating group %s on the form", group)
	}
	n := 0
	for {
		if _, ok := f.Fields[group+"["+strconv.Itoa(n)+"]."+"__row"]; !ok {
			break
		}
		n++
	}
	row := strings.ReplaceAll(tpl, group+"[0]", group+"["+strconv.Itoa(n)+"]")
	readFields(row, f.Fields, nil)
	return n
}

// submitPath is the form's action as a path the test server answers.
func (f pageForm) submitPath() string {
	return strings.TrimPrefix(f.Action, Prefix)
}

// submit posts the form exactly as parsed and edited.
func (e *env) submit(f pageForm) resp {
	e.t.Helper()
	if f.Method == "GET" {
		return e.do("GET", f.submitPath()+"?"+f.Fields.Encode(), "", nil)
	}
	return e.do(f.Method, f.submitPath(), "", f.Fields)
}

// follow loads the page a 303 points to.
func (e *env) follow(r resp) resp {
	e.t.Helper()
	e.want(r, 303)
	loc := strings.TrimPrefix(r.Header.Get("Location"), Prefix)
	return e.do("GET", loc, "", nil)
}

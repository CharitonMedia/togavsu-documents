package documents

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-documents/internal/tmpl"
)

// The second conformance set (PRD 12.8): DOCX fixtures, one or more for each rule in
// PRD 12.4. Each case in testdata/docx/cases is a folder holding the inner XML of the
// parts it uses (document.xml is the body's content; header1.xml, footer1.xml,
// footnotes.xml and endnotes.xml are whole parts' content), an optional values.json
// that replaces the shared context.json, and either expected.txt (an outline of every
// part after rendering) or expected.err (one line per problem the check must list, each
// a piece of text the problem must hold). All text is synthetic.

const docxCases = "testdata/docx/cases"

func TestDOCXConformance(t *testing.T) {
	ctx, err := os.ReadFile("testdata/docx/context.json")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(docxCases)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 15 {
		t.Fatalf("only %d DOCX cases", len(entries))
	}
	for _, e := range entries {
		dir := filepath.Join(docxCases, e.Name())
		t.Run(e.Name(), func(t *testing.T) {
			vals := ctx
			if b, err := os.ReadFile(filepath.Join(dir, "values.json")); err == nil {
				vals = b
			}
			d := caseDOCX(t, dir)
			if want, err := os.ReadFile(filepath.Join(dir, "expected.undefined")); err == nil {
				// An undefined name stops the render, naming the name and the paragraph.
				if problems, err := d.syntaxProblems(); err != nil || len(problems) > 0 {
					t.Fatalf("check: %v %v", problems, err)
				}
				lines := strings.Split(strings.TrimSpace(string(want)), "\n")
				var ue *undefinedError
				if err := renderDoc(d, jsonVals(t, vals)); !errors.As(err, &ue) || ue.Name != lines[0] || ue.Para != lines[1] {
					t.Fatalf("got %v, want %q in %q", err, lines[0], lines[1])
				}
				return
			}
			if want, err := os.ReadFile(filepath.Join(dir, "expected.err")); err == nil {
				problems, err := d.syntaxProblems()
				if err != nil {
					t.Fatal(err)
				}
				var lines []string
				for _, p := range problems {
					lines = append(lines, p.String())
				}
				got := strings.Join(lines, "\n")
				wants := strings.Split(strings.TrimSpace(string(want)), "\n")
				if len(problems) != len(wants) {
					t.Fatalf("%d problems, want %d:\n%s", len(problems), len(wants), got)
				}
				for i, w := range wants {
					if !strings.Contains(lines[i], w) {
						t.Fatalf("problem %d is %q, want it to hold %q", i+1, lines[i], w)
					}
				}
				// Rendering stops with the same problems and changes nothing.
				before, _ := d.bytes()
				var se *syntaxError
				if err := renderDoc(d, jsonVals(t, vals)); !errors.As(err, &se) {
					t.Fatalf("render: %v", err)
				}
				after, _ := d.bytes()
				if string(before) != string(after) {
					t.Fatal("a stopped render changed the document")
				}
				return
			}
			want, err := os.ReadFile(filepath.Join(dir, "expected.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if problems, err := d.syntaxProblems(); err != nil || len(problems) > 0 {
				t.Fatalf("check: %v %v", problems, err)
			}
			if err := renderDoc(d, jsonVals(t, vals)); err != nil {
				t.Fatal(err)
			}
			b, err := d.bytes()
			if err != nil {
				t.Fatal(err)
			}
			got := outlineDOCX(t, b)
			if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
				t.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
			wordValid(t, b)
		})
	}
}

// caseDOCX builds the DOCX of one case folder.
func caseDOCX(t *testing.T, dir string) *docx {
	t.Helper()
	read := func(name string) (string, bool) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", false
		}
		return strings.TrimRight(string(b), "\n"), true
	}
	body, ok := read("document.xml")
	if !ok {
		t.Fatal("the case has no document.xml")
	}
	extra := map[string]string{}
	wrap := map[string]func(string) string{
		"header1.xml": hdrPart, "footer1.xml": ftrPart,
		"footnotes.xml": func(s string) string {
			return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:footnotes ` + wNS + `>` + s + `</w:footnotes>`
		},
		"endnotes.xml": func(s string) string {
			return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:endnotes ` + wNS + `>` + s + `</w:endnotes>`
		},
		"settings.xml": func(s string) string {
			return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:settings ` + wNS + `>` + s + `</w:settings>`
		},
	}
	names := make([]string, 0, len(wrap))
	for n := range wrap {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if s, ok := read(n); ok {
			extra["word/"+n] = wrap[n](s)
		}
	}
	d, err := readDOCX(makeDOCXns(t, body, extra))
	if err != nil {
		t.Fatal(err)
	}
	// A component fills every slot first, as a run does.
	if comp, ok := read("component.xml"); ok {
		cd, err := readDOCX(makeDOCXns(t, comp, nil))
		if err != nil {
			t.Fatal(err)
		}
		cb, err := cd.componentBody()
		if err != nil {
			t.Fatal(err)
		}
		slots, err := d.slots()
		if err != nil {
			t.Fatal(err)
		}
		bodies := map[string]string{}
		for _, s := range slots {
			bodies[s] = cb
		}
		if err := d.fillSlots(bodies); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// docNS adds the drawing namespaces the picture cases use.
const docNS = wNS + ` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"`

// makeDOCXns is makeDOCX with the drawing namespaces declared on the document.
func makeDOCXns(t testing.TB, body string, extra map[string]string) []byte {
	t.Helper()
	d, err := readDOCX(blankDOCX(""))
	if err != nil {
		t.Fatal(err)
	}
	d.parts[documentPart] = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document ` + docNS + `><w:body>` + body + `<w:sectPr/></w:body></w:document>`)
	for name, x := range extra {
		if _, ok := d.parts[name]; !ok {
			d.names = append(d.names, name)
		}
		d.parts[name] = []byte(x)
	}
	b, err := d.bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// jsonVals reads values the way a run passes them: a map of names to values, keeping
// the JSON's key order inside each object.
func jsonVals(t *testing.T, b []byte) map[string]any {
	t.Helper()
	v, err := tmpl.FromJSON(b)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := v.(*tmpl.Dict)
	if !ok {
		t.Fatal("the values are not an object")
	}
	out := map[string]any{}
	for _, k := range d.Keys() {
		out[k], _ = d.Get(k)
	}
	return out
}

// outlineDOCX writes every text part of a DOCX as an outline: "== part", then one line
// per paragraph ("P" with [style] and #numId.level when set) and per table row ("ROW"
// with its cells' paragraphs, " / " between paragraphs and " | " between cells). Runs
// show their formatting: **bold**, _italic_, __underline__; a tab is <tab>, a line
// break <br>, a page break <page>, a picture [picture], a note mark [note], and a field
// {field}. Each part that changed settings shows them after "== settings".
func outlineDOCX(t *testing.T, b []byte) string {
	t.Helper()
	d, err := readDOCX(b)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, n := range d.textParts() {
		out.WriteString("== " + strings.TrimSuffix(strings.TrimPrefix(n, "word/"), ".xml") + "\n")
		for _, line := range outlinePart(t, string(d.parts[n])) {
			out.WriteString(line + "\n")
		}
	}
	if s, ok := d.parts[settingsPart]; ok && strings.Contains(string(s), "updateFields") {
		out.WriteString("== settings\nupdate fields on open\n")
	}
	return out.String()
}

func outlinePart(t *testing.T, x string) []string {
	t.Helper()
	if _, err := scanTags(x); err != nil {
		t.Fatalf("not XML: %v", err)
	}
	return outlinePartText(x)
}

func outlinePartText(x string) []string {
	tags, err := scanTags(x)
	if err != nil {
		return []string{"not XML"}
	}
	// A table inside a cell shows in that cell as [table: ROW ...; ROW ...].
	type tbl struct {
		rows      []string
		row, cell []string
	}
	var lines []string
	var stack []*tbl
	for i := 0; i < len(tags); i++ {
		g := tags[i]
		var top *tbl
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		switch {
		case g.name == "w:tbl" && g.kind == tagOpen:
			stack = append(stack, &tbl{})
		case g.name == "w:tbl" && g.kind == tagClose:
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				lines = append(lines, top.rows...)
			} else {
				outer := stack[len(stack)-1]
				outer.cell = append(outer.cell, "[table: "+strings.Join(top.rows, "; ")+"]")
			}
		case g.name == "w:tr" && g.kind == tagOpen:
			top.row = nil
		case g.name == "w:tr" && g.kind == tagClose:
			top.rows = append(top.rows, "ROW "+strings.Join(top.row, " | "))
		case g.name == "w:tc" && g.kind == tagOpen:
			top.cell = nil
		case g.name == "w:tc" && g.kind == tagClose:
			top.row = append(top.row, strings.Join(top.cell, " / "))
		case g.name == "w:p" && g.kind != tagClose:
			p := outlinePara(x, tags, i)
			if top != nil {
				top.cell = append(top.cell, strings.TrimPrefix(strings.TrimPrefix(p, "P"), " "))
			} else {
				lines = append(lines, p)
			}
			i = g.match
		}
	}
	return lines
}

func outlinePara(x string, tags []xtag, el int) string {
	g := tags[el]
	head := "P"
	if g.kind == tagSelf {
		return head
	}
	var b strings.Builder
	type piece struct{ f, s string }
	var pieces []piece
	f := ""
	for k := el + 1; k < g.match; k++ {
		h := tags[k]
		end := h.end
		if h.kind == tagOpen {
			end = elemEnd(tags, k)
		}
		switch {
		case h.name == "w:pPr" && h.kind != tagClose:
			ppr := x[h.start:end]
			if s := attrOf(ppr, "<w:pStyle", "w:val"); s != "" {
				head += "[" + s + "]"
			}
			if id := attrOf(ppr, "<w:numId", "w:val"); id != "" {
				head += "#" + id + "." + attrOf(ppr, "<w:ilvl", "w:val")
			}
			k = h.match
		case h.name == "w:r" && h.kind == tagOpen:
			f = ""
		case h.name == "w:rPr" && h.kind != tagClose:
			rpr := x[h.start:end]
			if strings.Contains(rpr, "<w:b/>") || strings.Contains(rpr, `<w:b w:val="1"/>`) || strings.Contains(rpr, `<w:b w:val="true"/>`) {
				f += "**"
			}
			if strings.Contains(rpr, "<w:i/>") {
				f += "_"
			}
			if strings.Contains(rpr, "<w:u ") {
				f += "__"
			}
			k = h.match
		case h.name == "w:t" && h.kind == tagOpen:
			pieces = append(pieces, piece{f, unescape(x[h.end:tags[h.match].start])})
			k = h.match
		case h.name == "w:tab" && h.kind != tagClose:
			pieces = append(pieces, piece{f, "<tab>"})
		case h.name == "w:br" && h.kind != tagClose:
			if strings.Contains(x[h.start:h.end], `w:type="page"`) {
				pieces = append(pieces, piece{f, "<page>"})
			} else {
				pieces = append(pieces, piece{f, "<br>"})
			}
		case (h.name == "w:drawing" || h.name == "w:pict") && h.kind != tagClose:
			inner := x[h.start:end]
			if a := strings.Index(inner, "<w:txbxContent"); a >= 0 {
				z := strings.LastIndex(inner, "</w:txbxContent>") + len("</w:txbxContent>")
				box := outlinePartText(inner[a:z])
				pieces = append(pieces, piece{f, "[text box: " + strings.Join(box, " / ") + "]"})
			} else {
				pieces = append(pieces, piece{f, "[picture]"})
			}
			k = h.match
		case (h.name == "w:footnoteReference" || h.name == "w:endnoteReference") && h.kind != tagClose:
			pieces = append(pieces, piece{f, "[note]"})
		case h.name == "w:fldChar" && h.kind != tagClose:
			switch attr(x[h.start:h.end], "w:fldCharType") {
			case "begin":
				pieces = append(pieces, piece{f, "{field "})
			case "end":
				pieces = append(pieces, piece{f, "}"})
			}
		case h.name == "w:instrText" && h.kind == tagOpen:
			pieces = append(pieces, piece{f, strings.TrimSpace(x[h.end:tags[h.match].start]) + " "})
			k = h.match
		}
	}
	// Merge runs with the same formatting, then mark each.
	var merged []piece
	for _, p := range pieces {
		if p.s == "" {
			continue
		}
		if n := len(merged); n > 0 && merged[n-1].f == p.f {
			merged[n-1].s += p.s
			continue
		}
		merged = append(merged, p)
	}
	for _, p := range merged {
		b.WriteString(p.f + p.s + reverse(p.f))
	}
	if b.Len() == 0 {
		return head
	}
	return head + " " + b.String()
}

func reverse(f string) string {
	r := []rune(f)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

// attrOf reads attribute a of the first element that starts with open in x.
func attrOf(x, open, a string) string {
	k := strings.Index(x, open)
	if k < 0 {
		return ""
	}
	e := strings.IndexByte(x[k:], '>')
	if e < 0 {
		return ""
	}
	return attr(x[k:k+e+1], a)
}

// wordValid checks what Word needs of every rendered part: well-formed XML, no table
// without rows, every cell ending in a paragraph, and drawing ids used once.
func wordValid(t *testing.T, b []byte) {
	t.Helper()
	d, err := readDOCX(b)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, n := range d.textParts() {
		x := string(d.parts[n])
		dec := xml.NewDecoder(strings.NewReader(x))
		for {
			if _, err := dec.Token(); err != nil {
				if err == io.EOF {
					break
				}
				t.Fatalf("%s is not well-formed: %v", n, err)
			}
		}
		tags, err := scanTags(x)
		if err != nil {
			t.Fatal(err)
		}
		for i, g := range tags {
			switch {
			case g.name == "w:tbl" && g.kind == tagOpen:
				if !strings.Contains(x[g.start:elemEnd(tags, i)], "<w:tr") {
					t.Fatalf("%s: a table with no rows", n)
				}
			case g.name == "w:sdtContent" && g.kind == tagSelf,
				g.name == "w:sdtContent" && g.kind == tagOpen && tags[g.match].start == g.end:
				t.Fatalf("%s: an empty content control", n)
			case g.name == "w:tc" && g.kind == tagClose:
				// The last child of a cell must be a paragraph.
				prev := tags[i-1]
				if !(prev.name == "w:p" && (prev.kind == tagClose || prev.kind == tagSelf)) {
					t.Fatalf("%s: a cell that doesn't end in a paragraph", n)
				}
			case g.name == "w:p" && g.kind != tagClose && attr(x[g.start:g.end], "w14:paraId") != "":
				id := "p" + attr(x[g.start:g.end], "w14:paraId")
				if ids[id] {
					t.Fatalf("%s: paragraph id %s used twice", n, id)
				}
				ids[id] = true
			case g.name == "wp:docPr":
				id := attr(x[g.start:g.end], "id")
				if ids[id] {
					t.Fatalf("%s: drawing id %s used twice", n, id)
				}
				ids[id] = true
			}
		}
	}
}

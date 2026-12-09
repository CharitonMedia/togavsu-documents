package documents

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/CharitonMedia/togavsu-documents/internal/tmpl"
)

// Filling a template from the values (PRD 12.4 and 12.5).
//
// A template written only with 1.x tokens ({{name}}, no block tags, comments or other
// expressions) fills exactly as 1.x filled it, byte for byte (MOD-TPL-02): each value
// goes into the run where its token began and nothing else changes. Any other template
// renders with the template language through the DOCX renderer in docxtmpl.go.

// undefinedError is a name the template uses that has no value for this viewer and
// matter. Generation stops and names it, the template and the paragraph.
type undefinedError struct {
	Name string
	Para string
}

func (e *undefinedError) Error() string {
	return e.Name + " has no value here (in the paragraph starting " + strconv.Quote(e.Para) + ")"
}

// openingWords is the start of a paragraph's text as the template holds it: the first
// eight words.
func openingWords(para string) string {
	f := strings.Fields(para)
	if len(f) > paraWords {
		f = f[:paraWords]
	}
	return strings.Join(f, " ")
}

// classic reports whether every tag in the template is a 1.x token: no block tags, no
// comments, and every {{ starts a {{name}} token.
func (d *docx) classic() bool {
	for _, n := range d.textParts() {
		for _, p := range paragraphTexts(string(d.parts[n])) {
			if strings.Contains(p, "{%") || strings.Contains(p, "{#") {
				return false
			}
			if strings.Contains(tokenRe.ReplaceAllString(p, ""), "{{") {
				return false
			}
		}
	}
	return true
}

// renderDoc fills every text part of d from vals. It stops at the first problem and
// leaves d as it was: an undefinedError for a name with no value, a syntaxError for a
// template the language can't read, a renderError for anything else that stops it.
func renderDoc(d *docx, vals map[string]any) error {
	if d.classic() {
		return fillClassic(d, vals)
	}
	conv := make(map[string]any, len(vals))
	for k, v := range vals {
		conv[k] = tmpl.FromGo(v)
	}
	out := map[string][]byte{}
	xref := false
	for _, n := range d.textParts() {
		x := string(d.parts[n])
		if hasCrossRef(x) {
			xref = true
		}
		y, err := renderXML(n, x, conv)
		if err != nil {
			return err
		}
		out[n] = []byte(y)
	}
	for n, b := range out {
		d.parts[n] = b
	}
	d.uniqueDrawingIDs()
	if xref {
		d.updateFieldsOnOpen()
	}
	return nil
}

// fillClassic is 1.x's fill: every token needs a value, then each is written into the
// run where it began.
func fillClassic(d *docx, vals map[string]any) error {
	for _, n := range d.textParts() {
		for _, p := range paragraphTexts(string(d.parts[n])) {
			for _, m := range tokenRe.FindAllStringSubmatch(p, -one) {
				name := m[firstGroup]
				if strings.HasPrefix(name, "slot:") {
					continue
				}
				if _, ok := vals[name]; !ok {
					return &undefinedError{Name: name, Para: openingWords(p)}
				}
			}
		}
	}
	d.fill(func(name string) (string, bool) {
		v, ok := vals[name]
		if !ok {
			return "", false
		}
		return pyText(v), true
	})
	return nil
}

// renderXML renders one part, or one text box's content: text boxes inside it first,
// each as its own template, then the part itself.
func renderXML(part, x string, vals map[string]any) (string, error) {
	x, err := eachTextBox(x, func(frag string) (string, error) { return renderXML(part, frag, vals) })
	if err != nil {
		return "", err
	}
	pt, problems, err := compilePart(part, x)
	if err != nil {
		return "", err
	}
	if len(problems) > zero {
		return "", &syntaxError{Problems: problems}
	}
	return pt.render(vals)
}

// eachTextBox replaces the inside of each outermost text box in x with what f makes of it.
func eachTextBox(x string, f func(string) (string, error)) (string, error) {
	if !strings.Contains(x, "<w:txbxContent") {
		return x, nil
	}
	tags, err := scanTags(x)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	pos := zero
	for i := zero; i < len(tags); i++ {
		t := tags[i]
		if t.name != "w:txbxContent" || t.kind != tagOpen {
			continue
		}
		closing := tags[t.match]
		y, err := f(x[t.end:closing.start])
		if err != nil {
			return "", err
		}
		if !strings.Contains(y, "<w:p") {
			// A text box needs at least one paragraph to open in Word.
			y += "<w:p/>"
		}
		b.WriteString(x[pos:t.end])
		b.WriteString(y)
		pos = closing.start
		i = t.match
	}
	b.WriteString(x[pos:])
	return b.String(), nil
}

// syntaxProblems checks every text part of a template the way generation reads it, and
// lists every problem: syntax errors, refused tags, and blocks that start and end in
// different places. A 1.x template has none.
func (d *docx) syntaxProblems() ([]Problem, error) {
	if d.classic() {
		return nil, nil
	}
	var out []Problem
	for _, n := range d.textParts() {
		var check func(x string) error
		check = func(x string) error {
			x, err := eachTextBox(x, func(frag string) (string, error) { return frag, check(frag) })
			if err != nil {
				return err
			}
			_, problems, err := compilePart(n, x)
			if err != nil {
				return err
			}
			out = append(out, problems...)
			return nil
		}
		if err := check(string(d.parts[n])); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// report lists what the template uses, part by part, for the template page.
func (d *docx) report() ([]partReport, error) {
	var out []partReport
	for _, n := range d.textParts() {
		var walk func(x string) error
		walk = func(x string) error {
			x, err := eachTextBox(x, func(frag string) (string, error) { return frag, walk(frag) })
			if err != nil {
				return err
			}
			pt, problems, err := compilePart(n, x)
			if err != nil {
				return err
			}
			if len(problems) == zero {
				out = append(out, partReport{pt: pt, r: pt.t.Inspect()})
			}
			return nil
		}
		if err := walk(string(d.parts[n])); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UseReport is one name a template reads and the places it reads it.
type UseReport struct {
	Name  string   `json:"name"`
	Where []string `json:"where"`
}

// BlockReport is one if, for or set block and where it starts and ends.
type BlockReport struct {
	Kind  string `json:"kind"`
	Tag   string `json:"tag"`
	Where string `json:"where"`
	Ends  string `json:"ends,omitempty"`
	Depth int    `json:"depth"`
}

// places lists every name the template reads and every block it holds, with where each
// one is, for the template page. A part with syntax problems is left out: the problems
// are listed instead.
func (d *docx) places() ([]UseReport, []BlockReport, error) {
	reps, err := d.report()
	if err != nil {
		return nil, nil, err
	}
	uses := []UseReport{}
	blocks := []BlockReport{}
	at := map[string]int{}
	for _, pr := range reps {
		for _, n := range pr.r.Names {
			i, ok := at[n.Path]
			if !ok {
				i = len(uses)
				at[n.Path] = i
				uses = append(uses, UseReport{Name: n.Path})
			}
			for _, p := range n.At {
				w := pr.where(p)
				if !containsString(uses[i].Where, w) {
					uses[i].Where = append(uses[i].Where, w)
				}
			}
		}
		for _, b := range pr.r.Blocks {
			br := BlockReport{Kind: b.Kind, Tag: b.Header, Where: pr.where(b.Pos), Depth: b.Depth}
			if b.Kind != "set" {
				br.Ends = pr.where(b.End)
			}
			blocks = append(blocks, br)
		}
	}
	return uses, blocks, nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// partReport is one part's Inspect report.
type partReport struct {
	pt *partTmpl
	r  tmpl.Report
}

// where names the place of a position in a part, for people.
func (pr partReport) where(p tmpl.Pos) string {
	s := partLabel(pr.pt.part)
	if p.Seg >= zero && p.Seg < len(pr.pt.segs) && pr.pt.segs[p.Seg].kind != segStruct {
		if w := cleanWords(openingWords(pr.pt.t.Segments()[p.Seg])); w != "" {
			s += ", paragraph starting " + strconv.Quote(w)
		}
	}
	return s
}

var crossRef = regexp.MustCompile(`(?s)<w:instrText[^>]*>\s*(?:REF|PAGEREF|NOTEREF)\b|<w:fldSimple[^>]*w:instr="\s*(?:REF|PAGEREF|NOTEREF)\b`)

// hasCrossRef reports whether a part holds a cross-reference field.
func hasCrossRef(x string) bool { return crossRef.MatchString(x) }

const settingsPart = "word/settings.xml"

// settingsAfter are the settings that come after updateFields in a settings part, in
// the order the format sets.
var settingsAfter = []string{"<w:hdrShapeDefaults", "<w:footnotePr", "<w:endnotePr", "<w:compat", "<w:docVars", "<w:rsids",
	"<m:mathPr", "<w:attachedSchema", "<w:themeFontLang", "<w:clrSchemeMapping", "<w:doNotIncludeSubdocsInStats",
	"<w:doNotAutoCompressPictures", "<w:forceUpgrade", "<w:captions", "<w:readModeInkLockDown", "<w:smartTagType",
	"<sl:schemaLibrary", "<w:shapeDefaults", "<w:doNotEmbedSmartTags", "<w:decimalSymbol", "<w:listSeparator", "</w:settings>"}

var updateFieldsTag = regexp.MustCompile(`<w:updateFields\b[^>]*/>`)

const updateFieldsOn = `<w:updateFields w:val="true"/>`

// updateFieldsOnOpen sets the flag that has Word update fields when the document opens,
// so cross-references follow sections an if block left out or a for block repeated.
func (d *docx) updateFieldsOnOpen() {
	x, ok := d.parts[settingsPart]
	if !ok {
		d.addSettingsPart()
		return
	}
	s := string(x)
	if updateFieldsTag.MatchString(s) {
		d.parts[settingsPart] = []byte(updateFieldsTag.ReplaceAllString(s, updateFieldsOn))
		return
	}
	at := -one
	for _, m := range settingsAfter {
		if k := strings.Index(s, m); k >= zero && (at < zero || k < at) {
			at = k
		}
	}
	if at < zero {
		return
	}
	d.parts[settingsPart] = []byte(s[:at] + updateFieldsOn + s[at:])
}

// addSettingsPart adds a settings part holding only the update flag, with its content
// type and its relationship from the document.
func (d *docx) addSettingsPart() {
	const rels = "word/_rels/document.xml.rels"
	const types = "[Content_Types].xml"
	r, ok1 := d.parts[rels]
	ct, ok2 := d.parts[types]
	if !ok1 || !ok2 {
		return
	}
	id := "rIdTogavsuSettings"
	rs := string(r)
	k := strings.LastIndex(rs, "</Relationships>")
	if k < zero {
		return
	}
	rs = rs[:k] + `<Relationship Id="` + id + `" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings" Target="settings.xml"/>` + rs[k:]
	cs := string(ct)
	k = strings.LastIndex(cs, "</Types>")
	if k < zero {
		return
	}
	cs = cs[:k] + `<Override PartName="/word/settings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"/>` + cs[k:]
	d.parts[rels] = []byte(rs)
	d.parts[types] = []byte(cs)
	d.parts[settingsPart] = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + updateFieldsOn + `</w:settings>`)
	d.names = append(d.names, settingsPart)
}

var docPrID = regexp.MustCompile(`(<wp:docPr\b[^>]*?\sid=")([0-9]+)(")`)

// uniqueDrawingIDs gives each drawing a document-wide unique id, since a for block can
// repeat a picture and Word refuses a document whose drawings share one.
func (d *docx) uniqueDrawingIDs() {
	parts := d.textParts()
	high := zero
	for _, n := range parts {
		for _, m := range docPrID.FindAllStringSubmatch(string(d.parts[n]), -one) {
			if v, err := strconv.Atoi(m[two]); err == nil && v > high {
				high = v
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range parts {
		s := string(d.parts[n])
		if !strings.Contains(s, "<wp:docPr") {
			continue
		}
		s = docPrID.ReplaceAllStringFunc(s, func(m string) string {
			g := docPrID.FindStringSubmatch(m)
			if !seen[g[two]] {
				seen[g[two]] = true
				return m
			}
			high++
			id := strconv.Itoa(high)
			seen[id] = true
			return g[one] + id + g[three]
		})
		d.parts[n] = []byte(s)
	}
}

// pyText writes a value as Jinja2 prints it: text as it is, True and False, None,
// whole numbers plainly, decimals as Python writes floats, and lists and objects as
// Python writes them.
func pyText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(t, ten)
	case int:
		return strconv.Itoa(t)
	case float64:
		return pyFloat(t)
	}
	return pyRepr(v)
}

// pyFloat is Python's repr of a float: the shortest text that reads back the same,
// with ".0" on whole numbers and an exponent outside 1e-4 to 1e16.
func pyFloat(f float64) string {
	switch {
	case math.IsInf(f, one):
		return "inf"
	case math.IsInf(f, -one):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	abs := math.Abs(f)
	if abs != float64(zero) && (abs < math.Pow10(-(two*two)) || abs >= math.Pow10(ten+five+one)) {
		s := strconv.FormatFloat(f, 'e', -one, float64Bits)
		mant, exp, _ := strings.Cut(s, "e")
		sign := exp[:one]
		digits := strings.TrimLeft(exp[one:], "0")
		if len(digits) < two {
			digits = strings.Repeat("0", two-len(digits)) + digits
		}
		return mant + "e" + sign + digits
	}
	s := strconv.FormatFloat(f, 'f', -one, float64Bits)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// pyRepr is Python's repr of a list or object of plain values.
func pyRepr(v any) string {
	switch t := v.(type) {
	case string:
		return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`, "\n", `\n`).Replace(t) + "'"
	case []any:
		parts := make([]string, zero, len(t))
		for _, e := range t {
			parts = append(parts, pyRepr(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		var keys []string
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, zero, len(keys))
		for _, k := range keys {
			parts = append(parts, pyRepr(k)+": "+pyRepr(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return pyText(v)
}

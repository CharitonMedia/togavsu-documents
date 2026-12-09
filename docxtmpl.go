package documents

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/CharitonMedia/togavsu-documents/internal/tmpl"
)

// Rendering a DOCX with the template language (PRD 12.4).
//
// Each text part (the body, every header and footer, the footnotes and the endnotes) is
// its own template, so no block can cross from one into another. Its paragraphs are the
// template's segments, in order, wherever they sit: in the body, in table cells, in
// content controls. A paragraph's segment is the text of its runs joined, so a tag split
// across runs reads as one tag. Tabs and line breaks are \t and \n in that text, and a
// picture, field or note mark is one object character, so an if block inside a
// paragraph takes them out with the text around them.
//
// Everything between paragraphs (where a table, row or cell opens and closes, a cell's
// properties, the section properties) is a segment of its own holding one marker
// character, so it repeats with a for block and goes with an if block exactly as the
// paragraphs around it do. After rendering, the output is put back together from the
// pieces the engine returns: each piece says which segment and offset it came from.
//
// The rules:
//   - A paragraph of only block tags and spaces is a control paragraph. Its segment is
//     read as the tags alone, so trim_blocks and lstrip_blocks take it out whole.
//   - A table row whose cells hold only block tags is a control row: the whole row is one
//     segment of its tags, so it goes and the rows between repeat or drop.
//   - A paragraph that rendered no text is removed, unless it was empty in the template.
//   - A paragraph that comes out of one template paragraph, in order, is edited in
//     place: text that stays keeps its own run, a value goes into the run where its {{
//     was, and nothing else in the paragraph changes. Anything else (a loop inside the
//     paragraph, or whitespace control joining two paragraphs) is rebuilt run by run,
//     each piece in the formatting of the run it came from.
//   - A block must start and end in the same place: the same table cell, the body, the
//     same note, or whole control rows. That is checked when the template is read.
//   - A table left with no rows is removed; a cell, note, header or footer left with no
//     paragraph gets an empty one, as Word requires.
//   - Text boxes render as their own templates, with the template's values.

const (
	markStruct = "" // a segment that stands for the XML between paragraphs
	markObject = "￼" // a picture, field mark, note mark or other object in a run
	// markKeep ends a paragraph that ends with a block tag or comment. Without it
	// trim_blocks would eat the paragraph break after the tag and join the paragraph to
	// the next one; in Word only a control paragraph goes. It is never written out.
	markKeep = ""
)

const (
	segPara   = 'p'
	segStruct = 's'
	segRow    = 'r'
)

const (
	tkLeaf  = 'l'
	tkOpen  = 'o'
	tkClose = 'c'
	tkPara  = 'p'
)

// ptok is one piece of a part: a paragraph, the opening or closing tag of an element
// that holds paragraphs, or a run of other XML.
type ptok struct {
	kind       byte
	start, end int
	name       string
	elem       int // the tag index of the element, for open, close and paragraph pieces
	parent     int // the tag index of the element it sits in, or -1
}

// atom is one thing in a paragraph that has a place in its text.
type atom struct {
	text   bool   // a w:t element; otherwise a tab, break or object
	xs, xe int    // the element in the part
	cs, ce int    // the content of a w:t element
	off    int    // where it starts in the paragraph's text
	s      string // the decoded text, or the marker character
	at, to []int  // the raw bytes behind each byte of s
	rpr    string // the run's properties
}

// dpara is one paragraph of a part.
type dpara struct {
	start, end int
	openEnd    int // the end of the <w:p> tag (end for <w:p/>)
	self       bool
	ppr        string
	atoms      []atom
	text       string
}

// segInfo says what a segment of the part's template is.
type segInfo struct {
	kind  byte
	tok   int // the token; for a control row, its opening tag
	last  int // for a control row, its closing token
	place int // the element the segment sits in, for the block check
	norm  bool
}

// partTmpl is one part read as a template.
type partTmpl struct {
	part  string // the part name, such as word/document.xml
	x     string
	tags  []xtag
	toks  []ptok
	paras map[int]*dpara // by token index
	segs  []segInfo
	kinds []tmpl.SegmentKind
	t     *tmpl.Template
}

// Problem is one thing wrong with a template, for the upload and save checks and the
// template page.
type Problem struct {
	Part      string `json:"part"`
	Paragraph string `json:"paragraph,omitempty"`
	Tag       string `json:"tag,omitempty"`
	Message   string `json:"message"`
}

func (p Problem) String() string {
	where := "In " + p.Part
	if p.Paragraph != "" {
		where += ", in the paragraph starting " + strconv.Quote(p.Paragraph)
	}
	return where + ": " + p.Message
}

// syntaxError is every problem found in a template's parts.
type syntaxError struct{ Problems []Problem }

func (e *syntaxError) Error() string {
	parts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		parts[i] = p.String()
	}
	return strings.Join(parts, "; ")
}

// renderError is a template that stopped while rendering for a reason other than an
// undefined name: text added to a number, a division by zero and the like.
type renderError struct {
	Part string
	Para string
	Msg  string
}

func (e *renderError) Error() string {
	s := "in " + e.Part
	if e.Para != "" {
		s += ", in the paragraph starting " + strconv.Quote(e.Para)
	}
	return s + ": " + e.Msg
}

// partLabel names a part for people.
func partLabel(part string) string {
	base := strings.TrimSuffix(strings.TrimPrefix(part, "word/"), ".xml")
	switch {
	case part == documentPart:
		return "the body"
	case base == "footnotes":
		return "the footnotes"
	case base == "endnotes":
		return "the endnotes"
	case strings.HasPrefix(base, "header"):
		return "a header"
	case strings.HasPrefix(base, "footer"):
		return "a footer"
	}
	return part
}

// cleanWords makes a paragraph's opening words readable: marker characters go.
func cleanWords(s string) string {
	s = strings.NewReplacer(markStruct, " ", markObject, " ", markKeep, "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// objectTags are run content that has no text of its own: each is one object character
// in the paragraph's text, kept or dropped as a whole.
var objectTags = map[string]bool{
	"w:drawing": true, "w:pict": true, "w:object": true, "mc:AlternateContent": true, "w:sym": true,
	"w:footnoteReference": true, "w:endnoteReference": true, "w:footnoteRef": true, "w:endnoteRef": true,
	"w:fldChar": true, "w:instrText": true, "w:delText": true, "w:delInstrText": true, "w:noBreakHyphen": true,
	"w:softHyphen": true, "w:separator": true, "w:continuationSeparator": true, "w:commentReference": true,
	"w:annotationRef": true, "w:pgNum": true, "w:dayShort": true, "w:monthShort": true, "w:yearShort": true,
	"w:dayLong": true, "w:monthLong": true, "w:yearLong": true, "w:ruby": true, "w:contentPart": true,
	"w:embedRegular": true, "w:embedBold": true, "m:oMath": true, "m:oMathPara": true, "w:fldData": true,
}

// readPart splits a part into its pieces and reads each paragraph's text.
func readPart(part, x string) (*partTmpl, error) {
	tags, err := scanTags(x)
	if err != nil {
		return nil, err
	}
	pt := &partTmpl{part: part, x: x, tags: tags, paras: map[int]*dpara{}}
	// Which elements hold a paragraph, and each element's children.
	hasPara := make([]bool, len(tags))
	children := map[int][]int{}
	var stack []int
	inPara := zero
	for i, t := range tags {
		if t.kind == tagClose {
			stack = stack[:len(stack)-one]
			if t.name == "w:p" {
				inPara--
			}
			continue
		}
		parent := -one
		if len(stack) > zero {
			parent = stack[len(stack)-one]
		}
		if inPara == zero {
			children[parent] = append(children[parent], i)
		}
		if t.name == "w:p" && inPara == zero {
			for _, a := range stack {
				hasPara[a] = true
			}
		}
		if t.kind == tagOpen {
			stack = append(stack, i)
			if t.name == "w:p" {
				inPara++
			}
		}
	}
	var emit func(el, parent int)
	leaf := func(s, e, parent int) {
		if e <= s {
			return
		}
		if n := len(pt.toks); n > zero && pt.toks[n-one].kind == tkLeaf && pt.toks[n-one].parent == parent && pt.toks[n-one].end == s {
			pt.toks[n-one].end = e
			return
		}
		pt.toks = append(pt.toks, ptok{kind: tkLeaf, start: s, end: e, parent: parent, elem: -one})
	}
	emit = func(el, parent int) {
		t := tags[el]
		switch {
		case t.name == "w:p":
			pt.toks = append(pt.toks, ptok{kind: tkPara, start: t.start, end: elemEnd(tags, el), name: t.name, elem: el, parent: parent})
			pt.paras[len(pt.toks)-one] = pt.readPara(el)
		case t.kind == tagOpen && hasPara[el]:
			pt.toks = append(pt.toks, ptok{kind: tkOpen, start: t.start, end: t.end, name: t.name, elem: el, parent: parent})
			pos := t.end
			for _, c := range children[el] {
				leaf(pos, tags[c].start, el)
				emit(c, el)
				pos = elemEnd(tags, c)
			}
			cl := tags[t.match]
			leaf(pos, cl.start, el)
			pt.toks = append(pt.toks, ptok{kind: tkClose, start: cl.start, end: cl.end, name: t.name, elem: el, parent: parent})
		default:
			leaf(t.start, elemEnd(tags, el), parent)
		}
	}
	pos := zero
	for _, c := range children[-one] {
		leaf(pos, tags[c].start, -one)
		emit(c, -one)
		pos = elemEnd(tags, c)
	}
	leaf(pos, len(x), -one)
	return pt, nil
}

// readPara reads the text of the paragraph whose opening tag is tag el.
func (pt *partTmpl) readPara(el int) *dpara {
	tags, x := pt.tags, pt.x
	t := tags[el]
	p := &dpara{start: t.start, end: elemEnd(tags, el), openEnd: t.end, self: t.kind == tagSelf}
	if p.self {
		return p
	}
	var b strings.Builder
	rpr := ""
	add := func(a atom) {
		a.off = b.Len()
		a.rpr = rpr
		b.WriteString(a.s)
		p.atoms = append(p.atoms, a)
	}
	for k := el + one; k < t.match; k++ {
		g := tags[k]
		end := g.end
		if g.kind == tagOpen {
			end = elemEnd(tags, k)
		}
		switch {
		case g.name == "w:pPr" && g.kind != tagClose:
			p.ppr = x[g.start:end]
			k = g.match
		case g.name == "w:r":
			rpr = ""
		case g.name == "w:rPr" && g.kind != tagClose:
			rpr = x[g.start:end]
			k = g.match
		case g.name == "w:t" && g.kind == tagOpen:
			cl := tags[g.match]
			s, at, to := unescapeXML(x[g.end:cl.start])
			if s != "" {
				add(atom{text: true, xs: g.start, xe: cl.end, cs: g.end, ce: cl.start, s: s, at: at, to: to})
			}
			k = g.match
		case (g.name == "w:tab" || g.name == "w:ptab") && g.kind != tagClose:
			add(atom{xs: g.start, xe: end, s: "\t"})
			k = g.match
		case (g.name == "w:br" || g.name == "w:cr") && g.kind != tagClose:
			s := "\n"
			if ty := attr(x[g.start:g.end], "w:type"); ty == "page" || ty == "column" {
				s = markObject
			}
			add(atom{xs: g.start, xe: end, s: s})
			k = g.match
		case objectTags[g.name] && g.kind != tagClose:
			add(atom{xs: g.start, xe: end, s: markObject})
			k = g.match
		}
	}
	p.text = b.String()
	return p
}

// segments builds the template's segments. With kinds from a first reading, control
// paragraphs read as their tags and control rows become one segment.
func (pt *partTmpl) segments(first *tmpl.Template, kinds []tmpl.SegmentKind) ([]string, []segInfo) {
	var texts []string
	var info []segInfo
	ctl := func(i int) (string, bool) {
		if first == nil || kinds[i] != tmpl.SegControl {
			return "", false
		}
		return first.SegmentTags(i)
	}
	for i := zero; i < len(pt.toks); i++ {
		tk := pt.toks[i]
		switch tk.kind {
		case tkPara:
			txt := pt.paras[i].text
			norm := false
			if s, ok := ctl(i); ok {
				txt, norm = s, true
			} else if first != nil && endsWithBlock(txt) {
				txt += markKeep
			}
			texts = append(texts, txt)
			info = append(info, segInfo{kind: segPara, tok: i, place: tk.parent, norm: norm})
		case tkOpen:
			if tk.name == "w:tr" && first != nil {
				if end, text, ok := pt.controlRow(i, first, kinds); ok {
					texts = append(texts, text)
					info = append(info, segInfo{kind: segRow, tok: i, last: end, place: tk.parent, norm: true})
					i = end
					continue
				}
			}
			texts = append(texts, markStruct)
			info = append(info, segInfo{kind: segStruct, tok: i, place: tk.parent})
		default:
			texts = append(texts, markStruct)
			info = append(info, segInfo{kind: segStruct, tok: i, place: tk.parent})
		}
	}
	return texts, info
}

// endsWithBlock reports whether text ends with a block tag or comment that trim_blocks
// would join to the next segment. A tag that ends with -%} asks for that join, so it
// keeps it.
func endsWithBlock(text string) bool {
	for _, end := range []string{"%}", "#}"} {
		if strings.HasSuffix(text, end) {
			rest := strings.TrimSuffix(text, end)
			return !strings.HasSuffix(rest, "-") && !strings.HasSuffix(rest, "+")
		}
	}
	return false
}

// controlRow reports whether the row that opens at token i is a control row: every
// paragraph in it is a control paragraph or empty, and at least one holds a tag. It
// answers the row's closing token and its tags, in order.
func (pt *partTmpl) controlRow(i int, first *tmpl.Template, kinds []tmpl.SegmentKind) (int, string, bool) {
	end := -one
	for j := i + one; j < len(pt.toks); j++ {
		if pt.toks[j].kind == tkClose && pt.toks[j].elem == pt.toks[i].elem {
			end = j
			break
		}
	}
	if end < zero {
		return zero, "", false
	}
	var b strings.Builder
	has := false
	for j := i + one; j < end; j++ {
		if pt.toks[j].kind != tkPara {
			continue
		}
		switch kinds[j] {
		case tmpl.SegEmpty:
		case tmpl.SegControl:
			has = true
			if s, ok := first.SegmentTags(j); ok {
				b.WriteString(s)
			} else {
				b.WriteString(pt.paras[j].text)
			}
		default:
			return zero, "", false
		}
	}
	return end, b.String(), has
}

// compilePart reads a part (or a text box's content) as a template. Problems are the
// syntax errors and blocks that start and end in different places; err is a part that
// isn't XML.
func compilePart(part, x string) (*partTmpl, []Problem, error) {
	pt, err := readPart(part, x)
	if err != nil {
		return nil, nil, err
	}
	texts, _ := pt.segments(nil, nil)
	first, _ := tmpl.ParseSegments(part, texts, tmpl.Options{Slots: true})
	kinds := first.SegmentKinds()
	texts, pt.segs = pt.segments(first, kinds)
	t, perr := tmpl.ParseSegments(part, texts, tmpl.Options{Slots: true})
	pt.t = t
	pt.kinds = t.SegmentKinds()
	var problems []Problem
	if perr != nil {
		var list tmpl.ErrorList
		if el, ok := perr.(tmpl.ErrorList); ok {
			list = el
		}
		for _, e := range list {
			problems = append(problems, pt.problem(e))
		}
		if len(list) == zero {
			problems = append(problems, Problem{Part: partLabel(part), Message: perr.Error()})
		}
		return pt, problems, nil
	}
	problems = append(problems, pt.checkBlocks(t.Body)...)
	return pt, problems, nil
}

// problem turns an engine error into a Problem.
func (pt *partTmpl) problem(e *tmpl.Error) Problem {
	p := Problem{Part: partLabel(pt.part), Tag: e.Tag, Message: e.Msg}
	if seg := e.Pos.Seg; seg >= zero && seg < len(pt.segs) && pt.segs[seg].kind != segStruct {
		p.Paragraph = cleanWords(e.Context)
	}
	return p
}

// checkBlocks finds blocks whose tags sit in different places.
func (pt *partTmpl) checkBlocks(nodes []tmpl.Node) []Problem {
	var out []Problem
	for _, n := range nodes {
		var kind string
		var tags []tmpl.Span
		var bodies [][]tmpl.Node
		switch x := n.(type) {
		case *tmpl.IfNode:
			kind = "if"
			for _, br := range x.Branches {
				tags = append(tags, br.Tag)
				bodies = append(bodies, br.Body)
			}
			if x.ElseTag != nil {
				tags = append(tags, *x.ElseTag)
			}
			tags = append(tags, x.EndTag)
			bodies = append(bodies, x.Else)
		case *tmpl.ForNode:
			kind = "for"
			tags = append(tags, x.Tag)
			if x.ElseTag != nil {
				tags = append(tags, *x.ElseTag)
			}
			tags = append(tags, x.EndTag)
			bodies = append(bodies, x.Body, x.Else)
		default:
			continue
		}
		start := pt.t.Pos(tags[0].Start).Seg
		for _, tg := range tags[one:] {
			seg := pt.t.Pos(tg.Start).Seg
			if pt.segs[seg].place != pt.segs[start].place {
				tagName := "end" + kind
				inner := strings.TrimSuffix(strings.TrimPrefix(pt.t.Source()[tg.Start:tg.End], "{%"), "%}")
				if word := strings.Fields(strings.Trim(inner, "-+ \t\n")); len(word) > zero {
					tagName = word[0]
				}
				out = append(out, Problem{
					Part:      partLabel(pt.part),
					Paragraph: cleanWords(pt.t.Segments()[start]),
					Tag:       kind,
					Message: "this " + kind + " block starts in " + pt.placeName(pt.segs[start].place, -one) + " but its " + tagName +
						" is in " + pt.placeName(pt.segs[seg].place, pt.segs[start].place) +
						". A block has to start and end in the same place: the body, one table cell, one note, or whole table rows.",
				})
				break
			}
		}
		for _, b := range bodies {
			out = append(out, pt.checkBlocks(b)...)
		}
	}
	return out
}

// placeName says where a segment sits, for people. other is a place already named, so
// a second table cell reads as another one.
func (pt *partTmpl) placeName(place, other int) string {
	if place < zero {
		return "the part itself"
	}
	name := pt.tags[place].name
	another := other >= zero && pt.tags[other].name == name
	switch name {
	case "w:body":
		return "the body"
	case "w:tc":
		if another {
			return "another table cell"
		}
		return "a table cell"
	case "w:tbl":
		if another {
			return "another table's rows"
		}
		return "a table's rows"
	case "w:hdr":
		return "the header"
	case "w:ftr":
		return "the footer"
	case "w:footnote":
		if another {
			return "another footnote"
		}
		return "a footnote"
	case "w:endnote":
		if another {
			return "another endnote"
		}
		return "an endnote"
	case "w:txbxContent":
		return "a text box"
	case "w:sdtContent", "w:sdt":
		if another {
			return "another content control"
		}
		return "a content control"
	}
	return "another part of the page"
}

// frame is an element being written: its opening tag and what goes inside it.
type frame struct {
	name    string
	open    string
	buf     strings.Builder
	rows    int
	blocks  int
	lastTbl bool
	empty   bool // a content control whose content is now empty
}

// writer puts a part back together from the rendered pieces.
type writer struct {
	pt    *partTmpl
	stack []*frame
	cur   []tmpl.Piece
	times map[int]int // how many times each paragraph token has been written
	err   error
}

// render renders the part with the values (already converted with tmpl.FromGo).
func (pt *partTmpl) render(vals map[string]any) (string, error) {
	pieces, err := pt.t.RenderPieces(vals)
	if err != nil {
		return "", pt.renderErr(err)
	}
	w := &writer{pt: pt, stack: []*frame{{}}, times: map[int]int{}}
	for _, p := range pieces {
		info := pt.segs[p.Pos.Seg]
		switch info.kind {
		case segStruct:
			if p.Kind == tmpl.PieceBreak {
				continue
			}
			w.flush(-one)
			w.token(info.tok)
		case segRow:
			if p.Kind == tmpl.PieceBreak {
				w.flush(p.Pos.Seg)
			}
		default:
			if p.Kind == tmpl.PieceBreak {
				w.flush(p.Pos.Seg)
				continue
			}
			if info.norm {
				continue // a control paragraph writes nothing of its own
			}
			if p.Kind == tmpl.PieceText && strings.HasSuffix(p.Text, markKeep) {
				p.Text = strings.TrimSuffix(p.Text, markKeep)
				if p.Text == "" {
					continue
				}
			}
			w.cur = append(w.cur, p)
		}
		if w.err != nil {
			return "", w.err
		}
	}
	w.flush(-one)
	if w.err != nil {
		return "", w.err
	}
	if len(w.stack) != one {
		return "", errBlocksCross
	}
	return w.stack[0].buf.String(), nil
}

var errBlocksCross = &renderError{Part: "the template", Msg: "its blocks don't line up with its tables; start and end each block in the same table cell, or use whole control rows"}

// renderErr turns an engine error into the module's errors.
func (pt *partTmpl) renderErr(err error) error {
	e, ok := err.(*tmpl.Error)
	if !ok {
		return err
	}
	para := cleanWords(e.Context)
	if e.Pos.Seg >= zero && e.Pos.Seg < len(pt.segs) && pt.segs[e.Pos.Seg].kind == segStruct {
		para = ""
	}
	if e.Kind == tmpl.KindUndefined && e.Name != "" {
		return &undefinedError{Name: e.Name, Para: para}
	}
	if e.Kind == tmpl.KindSyntax || e.Kind == tmpl.KindRefused {
		return &syntaxError{Problems: []Problem{pt.problem(e)}}
	}
	return &renderError{Part: partLabel(pt.part), Para: para, Msg: safeMsg(e.Msg)}
}

// safeMsg keeps a value out of a message that a failed run stores: the engine quotes
// the text it couldn't read as a number.
func safeMsg(msg string) string {
	if strings.HasPrefix(msg, "invalid literal for int()") {
		return "a value couldn't be read as a whole number"
	}
	return msg
}

func (w *writer) top() *frame { return w.stack[len(w.stack)-one] }

// token writes the XML between paragraphs: a run of other XML, or an element's opening
// or closing tag.
func (w *writer) token(i int) {
	tk := w.pt.toks[i]
	xml := w.pt.x[tk.start:tk.end]
	switch tk.kind {
	case tkLeaf:
		w.top().buf.WriteString(xml)
	case tkOpen:
		w.stack = append(w.stack, &frame{name: tk.name, open: xml})
	case tkClose:
		f := w.top()
		if len(w.stack) == one || f.name != tk.name {
			w.err = errBlocksCross
			return
		}
		w.stack = w.stack[:len(w.stack)-one]
		parent := w.top()
		switch tk.name {
		case "w:tbl":
			if f.rows == zero {
				return // every row went: the table goes too
			}
			parent.lastTbl = true
			parent.blocks++
		case "w:tr":
			parent.rows++
		case "w:sdtContent":
			// Rows inside a content control count for the table around it.
			parent.rows += f.rows
			parent.empty = f.blocks == zero && f.rows == zero && strings.TrimSpace(f.buf.String()) == ""
			parent.blocks += f.blocks
			parent.lastTbl = f.lastTbl
		case "w:sdt":
			if f.empty {
				return // a content control whose paragraphs, rows or cells all went
			}
			parent.rows += f.rows
			parent.blocks++
			parent.lastTbl = f.lastTbl
		case "w:tc", "w:footnote", "w:endnote", "w:txbxContent", "w:hdr", "w:ftr":
			if f.blocks == zero || f.lastTbl {
				f.buf.WriteString("<w:p/>")
			}
			parent.blocks++
			parent.lastTbl = false
		default:
			parent.blocks++
			parent.lastTbl = false
		}
		parent.buf.WriteString(f.open)
		parent.buf.WriteString(f.buf.String())
		parent.buf.WriteString(xml)
	}
}

// flush writes the paragraph built from the pieces gathered since the last break.
// brk is the segment whose end is the break, or -1.
func (w *writer) flush(brk int) {
	pieces := w.cur
	w.cur = nil
	pt := w.pt
	if len(pieces) == zero {
		// Only a paragraph that was empty in the template comes out empty.
		if brk >= zero && pt.segs[brk].kind == segPara && pt.kinds[brk] == tmpl.SegEmpty {
			tok := pt.segs[brk].tok
			p := pt.paras[tok]
			w.para(tok, pt.x[p.start:p.end])
		}
		return
	}
	blank, allEmpty := true, true
	for _, pc := range pieces {
		if pt.kinds[pc.Pos.Seg] != tmpl.SegEmpty {
			allEmpty = false
		}
		if pc.Kind == tmpl.PieceValue && pc.Text != "" || pc.Kind == tmpl.PieceText && strings.Trim(pc.Text, " ") != "" {
			blank = false
		}
	}
	if blank && !allEmpty {
		return // only expressions and tags, and they wrote nothing
	}
	seg := pieces[0].Pos.Seg
	tok := pt.segs[seg].tok
	if xml, ok := w.inPlace(seg, pieces); ok {
		w.para(tok, xml)
		return
	}
	w.para(tok, w.rebuild(pieces))
}

var (
	paraIDAttr  = regexp.MustCompile(`\s+w14:(?:paraId|textId)="[^"]*"`)
	bookmarkTag = regexp.MustCompile(`<w:bookmark(?:Start|End)\b[^>]*/>`)
)

// para writes one output paragraph. A paragraph written a second time (in a loop)
// drops its paragraph ids and bookmarks, which Word needs to be unique.
func (w *writer) para(tok int, xml string) {
	w.times[tok]++
	if w.times[tok] > one {
		xml = paraIDAttr.ReplaceAllString(xml, "")
		xml = bookmarkTag.ReplaceAllString(xml, "")
	}
	f := w.top()
	f.buf.WriteString(xml)
	f.blocks++
	f.lastTbl = false
}

// inPlace edits the template paragraph when the pieces come from it alone, in order:
// kept text stays in its own element, each value goes where its {{ was, and the rest
// of the paragraph's XML is untouched.
func (w *writer) inPlace(seg int, pieces []tmpl.Piece) (string, bool) {
	pt := w.pt
	info := pt.segs[seg]
	if info.kind != segPara || info.norm {
		return "", false
	}
	p := pt.paras[info.tok]
	keep := make([]bool, len(p.text))
	inserts := map[int][]string{}
	last := zero
	for _, pc := range pieces {
		if pc.Pos.Seg != seg {
			return "", false
		}
		off := pc.Pos.SegOff
		if off < last {
			return "", false
		}
		switch pc.Kind {
		case tmpl.PieceText:
			if off+len(pc.Text) > len(p.text) || p.text[off:off+len(pc.Text)] != pc.Text {
				return "", false
			}
			for k := off; k < off+len(pc.Text); k++ {
				keep[k] = true
			}
			last = off + len(pc.Text)
		case tmpl.PieceValue:
			inserts[off] = append(inserts[off], fillValue(pc.Text))
			last = off + one
		}
	}
	x := pt.x
	var out strings.Builder
	pos := p.start
	for _, a := range p.atoms {
		if !a.text {
			if keep[a.off] {
				continue
			}
			out.WriteString(x[pos:a.xs])
			pos = a.xe
			continue
		}
		raw := x[a.cs:a.ce]
		var nb strings.Builder
		changed := false
		lastRaw := -one
		for k := zero; k < len(a.s); k++ {
			if ins, ok := inserts[a.off+k]; ok {
				for _, v := range ins {
					nb.WriteString(v)
				}
				changed = true
			}
			if !keep[a.off+k] {
				changed = true
				continue
			}
			if a.at[k] != lastRaw {
				nb.WriteString(raw[a.at[k]:a.to[k]])
				lastRaw = a.at[k]
			}
		}
		if !changed {
			continue
		}
		out.WriteString(x[pos:a.xs])
		out.WriteString(`<w:t xml:space="preserve">` + nb.String() + `</w:t>`)
		pos = a.xe
	}
	out.WriteString(x[pos:p.end])
	return out.String(), true
}

// rebuild writes a paragraph from pieces of one or more template paragraphs, run by
// run, each piece in the formatting of the run it came from. The paragraph takes the
// properties of the template paragraph where it begins.
func (w *writer) rebuild(pieces []tmpl.Piece) string {
	pt := w.pt
	first := pt.paras[pt.segs[pieces[0].Pos.Seg].tok]
	var out strings.Builder
	if first == nil || first.self {
		out.WriteString("<w:p>")
	} else {
		out.WriteString(pt.x[first.start:first.openEnd])
		out.WriteString(first.ppr)
	}
	run := func(rpr, inner string) {
		out.WriteString("<w:r>" + rpr + inner + "</w:r>")
	}
	for _, pc := range pieces {
		info := pt.segs[pc.Pos.Seg]
		p := pt.paras[info.tok]
		if info.kind != segPara || info.norm || p == nil {
			continue
		}
		switch pc.Kind {
		case tmpl.PieceValue:
			a := atomAt(p, pc.Pos.SegOff)
			rpr := ""
			if a != nil {
				rpr = a.rpr
			}
			run(rpr, `<w:t xml:space="preserve">`+fillValue(pc.Text)+`</w:t>`)
		case tmpl.PieceText:
			off := pc.Pos.SegOff
			end := off + len(pc.Text)
			for off < end {
				a := atomAt(p, off)
				if a == nil {
					break
				}
				stop := min(end, a.off+len(a.s))
				if !a.text {
					run(a.rpr, pt.x[a.xs:a.xe])
				} else {
					var nb strings.Builder
					lastRaw := -one
					raw := pt.x[a.cs:a.ce]
					for k := off - a.off; k < stop-a.off; k++ {
						if a.at[k] != lastRaw {
							nb.WriteString(raw[a.at[k]:a.to[k]])
							lastRaw = a.at[k]
						}
					}
					run(a.rpr, `<w:t xml:space="preserve">`+nb.String()+`</w:t>`)
				}
				off = stop
			}
		}
	}
	out.WriteString("</w:p>")
	return out.String()
}

// atomAt is the atom holding byte off of a paragraph's text.
func atomAt(p *dpara, off int) *atom {
	i := sort.Search(len(p.atoms), func(i int) bool { return p.atoms[i].off+len(p.atoms[i].s) > off })
	if i < len(p.atoms) && p.atoms[i].off <= off {
		return &p.atoms[i]
	}
	return nil
}

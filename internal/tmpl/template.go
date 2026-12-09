package tmpl

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// Options changes how a template is read.
type Options struct {
	// Slots reads {{slot:name}} (lower-case letters, digits and underscores) as a slot
	// marker instead of refusing it. The documents module fills slots before it renders;
	// a slot still in place when rendering is an error.
	Slots bool
}

// Template is a parsed template.
type Template struct {
	// Name is how errors name the template.
	Name string
	// Body is the syntax tree.
	Body []Node

	src      string
	segs     []string
	segStart []int // offset where each segment starts in src
	spans    []tagSpan
	lines    []int // offset where each line starts
	// starts[k] counts the bytes that start a character in src[:k*colBlock], so a
	// column on a long line is found without counting from the line's start each time.
	starts []int
}

// colBlock is the stride of Template.starts; lines shorter than colLong are counted
// directly.
const (
	colBlock = sixtyFour
	colLong  = colBlock * sixtyFour
)

// Pos is a place in a template.
type Pos struct {
	Offset int // byte offset in the whole normalized source
	Line   int // 1-based line in the whole source
	Col    int // 1-based column, in characters
	Seg    int // index of the segment (paragraph) that holds it
	SegOff int // byte offset within that segment
}

// normalizeNewlines turns "\r\n" and "\r" into "\n", as Jinja2 does before lexing.
func normalizeNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// Parse reads a template held in one string. Each line is a segment, so errors quote
// the line where they are and RenderPieces reports a Break at every line end.
func Parse(name, src string) (*Template, error) {
	return ParseSegments(name, strings.Split(normalizeNewlines(src), "\n"), Options{})
}

// ParseOptions is Parse with options.
func ParseOptions(name, src string, opts Options) (*Template, error) {
	return ParseSegments(name, strings.Split(normalizeNewlines(src), "\n"), opts)
}

// ParseSegments reads a template made of segments, such as a DOCX's paragraphs in
// order. The source is the segments joined with "\n"; that newline is the segment
// boundary, so a block tag alone in a segment removes the whole segment (trim_blocks
// and lstrip_blocks), the same as a block tag alone on a line in Jinja2. A newline
// inside a segment (a line break within a paragraph) is ordinary text. Errors list
// every problem found, as an ErrorList.
func ParseSegments(name string, segs []string, opts Options) (*Template, error) {
	t := &Template{Name: name}
	if len(segs) == 0 {
		segs = []string{""}
	}
	t.segs = make([]string, len(segs))
	t.segStart = make([]int, len(segs))
	var b strings.Builder
	for i, s := range segs {
		if i > zero {
			b.WriteByte('\n')
		}
		t.segStart[i] = b.Len()
		s = normalizeNewlines(s)
		t.segs[i] = s
		b.WriteString(s)
	}
	t.src = b.String()
	t.lines = []int{zero}
	t.starts = make([]int, len(t.src)/colBlock+one)
	n := zero
	for i := 0; i < len(t.src); i++ {
		if i%colBlock == zero {
			t.starts[i/colBlock] = n
		}
		if utf8.RuneStart(t.src[i]) {
			n++
		}
		if t.src[i] == '\n' {
			t.lines = append(t.lines, i+1)
		}
	}
	if len(t.src)%colBlock == zero {
		t.starts[len(t.src)/colBlock] = n
	}
	lx := &lexer{src: t.src, slots: opts.Slots, t: t}
	lx.run()
	t.spans = lx.spans
	body, perrs := parseTokens(t, lx.toks)
	if off := tooDeep(body, zero); off >= zero {
		perrs = append(perrs, t.newError(KindSyntax, off, "", nestingMsg))
	}
	if hasNestingError(perrs) {
		// Rendering or inspecting a tree this deep could exhaust the stack.
		body = nil
	}
	t.Body = body
	errs := append(ErrorList{}, lx.errs...)
	if !lx.failure {
		errs = append(errs, perrs...)
	} else {
		// A comment or tag that never closes swallows the rest; parser errors after it
		// would only repeat the problem.
		for _, e := range perrs {
			if e.Pos.Offset < lx.errs[len(lx.errs)-1].Pos.Offset {
				errs = append(errs, e)
			}
		}
	}
	if len(errs) > 0 {
		sort.SliceStable(errs, func(i, j int) bool { return errs[i].Pos.Offset < errs[j].Pos.Offset })
		return t, errs
	}
	return t, nil
}

func hasNestingError(errs []*Error) bool {
	for _, e := range errs {
		if e.Msg == nestingMsg {
			return true
		}
	}
	return false
}

// Source is the normalized source the offsets refer to.
func (t *Template) Source() string { return t.src }

// Segments is the template's segments after newline normalization.
func (t *Template) Segments() []string { return t.segs }

// Pos turns a source offset into a position.
func (t *Template) Pos(off int) Pos { return t.position(off) }

func (t *Template) position(off int) Pos {
	if off < zero {
		off = zero
	}
	if off > len(t.src) {
		off = len(t.src)
	}
	seg := sort.Search(len(t.segStart), func(i int) bool { return t.segStart[i] > off }) - 1
	if seg < zero {
		seg = zero
	}
	line := sort.Search(len(t.lines), func(i int) bool { return t.lines[i] > off })
	ls := t.lines[line-1]
	col := zero
	if off-ls < colLong {
		col = utf8.RuneCountInString(t.src[ls:off])
	} else {
		// A long line: count character starts through the block table. This matches
		// RuneCountInString for valid UTF-8, which a template's text is.
		col = t.charStarts(off) - t.charStarts(ls)
	}
	return Pos{
		Offset: off,
		Line:   line,
		Col:    col + 1,
		Seg:    seg,
		SegOff: off - t.segStart[seg],
	}
}

// charStarts counts the bytes that start a character in src[:off].
func (t *Template) charStarts(off int) int {
	k := off / colBlock
	n := t.starts[k]
	for i := k * colBlock; i < off; i++ {
		if utf8.RuneStart(t.src[i]) {
			n++
		}
	}
	return n
}

// PieceKind says what a rendered piece is.
type PieceKind int

const (
	// PieceText is template text, kept after whitespace control.
	PieceText PieceKind = iota
	// PieceValue is the text an {{ expression }} printed. Pos is where the {{ is.
	PieceValue
	// PieceBreak is a segment boundary that survived whitespace control: the segment Pos
	// points into ends here. Its Text is "\n".
	PieceBreak
)

// Piece is one part of the rendered output, with where it came from in the template.
// Joining every piece's Text gives the rendered text.
type Piece struct {
	Kind PieceKind
	Text string
	Pos  Pos
}

// Render renders the template with the given values. Values go through FromGo; pass
// *Dict values to keep a key order.
func (t *Template) Render(vars map[string]any) (string, error) {
	pieces, err := t.RenderPieces(vars)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range pieces {
		b.WriteString(p.Text)
	}
	return b.String(), nil
}

// RenderPieces renders the template and returns the output as pieces tied to the
// template's segments, so a caller can rebuild paragraphs: each PieceBreak ends an
// output paragraph, and a loop repeats the pieces of the segments inside it. Rendering
// stops at the first error, which is an *Error.
func (t *Template) RenderPieces(vars map[string]any) ([]Piece, error) {
	ctx := map[string]Value{}
	for k, v := range vars {
		ctx[k] = FromGo(v)
	}
	ev := &evaluator{t: t, ctx: ctx, scope: &scope{vars: map[string]Value{}}}
	if err := ev.render(t.Body); err != nil {
		return nil, err
	}
	return ev.out, nil
}

// emitText adds template text starting at off, split at segment boundaries.
func (ev *evaluator) emitText(off int, text string) error {
	t := ev.t
	end := off + len(text)
	// The boundary after segment i is at segStart[i+1]-1.
	i := sort.Search(len(t.segStart), func(i int) bool { return t.segStart[i] > off })
	cur := off
	for ; i < len(t.segStart); i++ {
		b := t.segStart[i] - 1
		if b >= end {
			break
		}
		if b > cur {
			if err := ev.emit(Piece{Kind: PieceText, Text: t.src[cur:b], Pos: t.position(cur)}); err != nil {
				return err
			}
		}
		if err := ev.emit(Piece{Kind: PieceBreak, Text: "\n", Pos: t.position(b)}); err != nil {
			return err
		}
		cur = b + 1
	}
	if cur < end {
		return ev.emit(Piece{Kind: PieceText, Text: t.src[cur:end], Pos: t.position(cur)})
	}
	return nil
}

package tmpl

import (
	"sort"
	"strings"
)

// Report is what a template uses, for the template page (PRD 12.7).
type Report struct {
	// Names are the values the template reads from outside itself, as dotted paths
	// ("client.full_name", "answers.children"), in order of first use. Names a template
	// sets itself, loop variables, loop and namespace are left out.
	Names []NameUse
	// Blocks are the if, for and set tags in source order.
	Blocks []BlockInfo
	// Slots are the {{slot:name}} markers, when the template was read with Slots on.
	Slots []SlotUse
}

// NameUse is one outside value and every place it is read.
type NameUse struct {
	Path string // dotted path as written
	Root string // the first name of the path
	At   []Pos
}

// BlockInfo is one block tag.
type BlockInfo struct {
	Kind   string // "if", "for" or "set"
	Header string // the opening tag as written
	Pos    Pos    // the opening tag
	End    Pos    // the {% endif %} or {% endfor %} tag; the set tag itself for set
	Depth  int    // how many blocks it sits inside
}

// SlotUse is one slot marker.
type SlotUse struct {
	Name string
	Pos  Pos
}

// Inspect lists the names, blocks and slots a template uses.
func (t *Template) Inspect() Report {
	in := &inspector{t: t, index: map[string]int{}}
	in.nodes(t.Body, map[string]bool{}, zero)
	return in.r
}

type inspector struct {
	t     *Template
	r     Report
	index map[string]int
}

func (in *inspector) use(path string, off int) {
	pos := in.t.position(off)
	if i, ok := in.index[path]; ok {
		in.r.Names[i].At = append(in.r.Names[i].At, pos)
		return
	}
	root, _, _ := strings.Cut(path, ".")
	root, _, _ = strings.Cut(root, "[")
	in.index[path] = len(in.r.Names)
	in.r.Names = append(in.r.Names, NameUse{Path: path, Root: root, At: []Pos{pos}})
}

func (in *inspector) header(s Span) string {
	return strings.Join(strings.Fields(in.t.src[s.Start:s.End]), " ")
}

func copyLocal(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// nodes walks statements. local holds names set before this point in this or an outer
// scope. A set inside an if counts after the if only when every path through it sets
// the name; on other paths the name may come from outside, as Jinja2 scopes it. A set
// inside a for's body or else never counts after the loop.
func (in *inspector) nodes(ns []Node, local map[string]bool, depth int) {
	for _, n := range ns {
		switch x := n.(type) {
		case *OutputNode:
			in.expr(x.X, local)
		case *SlotNode:
			in.r.Slots = append(in.r.Slots, SlotUse{Name: x.Name, Pos: in.t.position(x.Start)})
		case *IfNode:
			end := x.EndTag
			if end.End == zero {
				end = Span{x.Start, x.Start}
			}
			in.r.Blocks = append(in.r.Blocks, BlockInfo{Kind: "if", Header: in.header(x.Branches[0].Tag), Pos: in.t.position(x.Start), End: in.t.position(end.Start), Depth: depth})
			// Each path through the if starts from the names set before it. Afterwards a
			// name counts as set only when every path sets it; with no else, the path
			// that skips every branch sets nothing.
			var paths []map[string]bool
			for _, br := range x.Branches {
				if br.Cond != nil {
					in.expr(br.Cond, local)
				}
				path := copyLocal(local)
				in.nodes(br.Body, path, depth+1)
				paths = append(paths, path)
			}
			path := copyLocal(local)
			in.nodes(x.Else, path, depth+1)
			paths = append(paths, path)
			for name := range paths[0] {
				every := true
				for _, p := range paths[one:] {
					if !p[name] {
						every = false
						break
					}
				}
				if every {
					local[name] = true
				}
			}
		case *ForNode:
			end := x.EndTag
			if end.End == zero {
				end = Span{x.Start, x.Start}
			}
			in.r.Blocks = append(in.r.Blocks, BlockInfo{Kind: "for", Header: in.header(x.Tag), Pos: in.t.position(x.Start), End: in.t.position(end.Start), Depth: depth})
			if x.Iter != nil {
				in.expr(x.Iter, local)
			}
			inner := copyLocal(local)
			for _, tg := range x.Targets {
				inner[tg] = true
			}
			inner["loop"] = true
			in.nodes(x.Body, inner, depth+1)
			in.nodes(x.Else, copyLocal(local), depth+1)
		case *SetNode:
			in.r.Blocks = append(in.r.Blocks, BlockInfo{Kind: "set", Header: in.header(x.Span), Pos: in.t.position(x.Start), End: in.t.position(x.Start), Depth: depth})
			if x.Value != nil {
				in.expr(x.Value, local)
			}
			if x.NSAttr == "" {
				for _, tg := range x.Targets {
					local[tg] = true
				}
			}
		}
	}
}

func (in *inspector) expr(e Expr, local map[string]bool) {
	if e == nil {
		return
	}
	// A plain name and attribute chain is one use of its full path.
	if p := pathOf(e); p != "" && !strings.Contains(p, "[") {
		root, _, _ := strings.Cut(p, ".")
		if !local[root] && root != "namespace" {
			in.use(p, spanOf(e).Start)
		}
		return
	}
	switch x := e.(type) {
	case *Name:
		if !local[x.Name] && x.Name != "namespace" {
			in.use(x.Name, x.Start)
		}
	case *ListLit:
		in.exprs(x.Items, local)
	case *TupleLit:
		in.exprs(x.Items, local)
	case *Getattr:
		in.expr(x.X, local)
	case *Getitem:
		in.expr(x.X, local)
		in.expr(x.Index, local)
	case *SliceExpr:
		in.expr(x.Start, local)
		in.expr(x.Stop, local)
		in.expr(x.Step, local)
	case *Unary:
		in.expr(x.X, local)
	case *Binary:
		in.expr(x.X, local)
		in.expr(x.Y, local)
	case *Concat:
		in.exprs(x.Items, local)
	case *Compare:
		in.expr(x.X, local)
		for _, op := range x.Ops {
			in.expr(op.Y, local)
		}
	case *CondExpr:
		in.expr(x.Then, local)
		in.expr(x.Cond, local)
		in.expr(x.Else, local)
	case *Filter:
		in.expr(x.X, local)
		in.exprs(x.Args, local)
		for _, kw := range x.Kwargs {
			in.expr(kw.Value, local)
		}
	case *Test:
		in.expr(x.X, local)
		in.exprs(x.Args, local)
	case *Call:
		if g, ok := x.Fn.(*Getattr); ok {
			in.expr(g.X, local)
		} else {
			in.expr(x.Fn, local)
		}
		in.exprs(x.Args, local)
		for _, kw := range x.Kwargs {
			in.expr(kw.Value, local)
		}
	}
}

func (in *inspector) exprs(es []Expr, local map[string]bool) {
	for _, e := range es {
		in.expr(e, local)
	}
}

// RootNames lists the distinct first names of Report.Names, sorted.
func (r Report) RootNames() []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range r.Names {
		if !seen[n.Root] {
			seen[n.Root] = true
			out = append(out, n.Root)
		}
	}
	sort.Strings(out)
	return out
}

// SegmentKind says what a segment holds, for the DOCX rules in PRD 12.4.
type SegmentKind int

const (
	// SegEmpty is a segment that was empty, or only spaces, in the template.
	SegEmpty SegmentKind = iota
	// SegControl holds only block tags and comments, with nothing else but spaces: a
	// control paragraph, removed from the output.
	SegControl
	// SegExpr holds only {{ }} expressions (and spaces, block tags or comments): removed
	// when every expression in it rendered empty.
	SegExpr
	// SegText holds template text.
	SegText
)

// SegmentKinds classifies each segment. A tag that spans several segments counts in
// each of them.
func (t *Template) SegmentKinds() []SegmentKind {
	cover := make([]byte, len(t.src))
	for _, sp := range t.spans {
		for i := sp.start; i < sp.end && i < len(cover); i++ {
			if cover[i] == zero || sp.kind == 'v' {
				cover[i] = sp.kind
			}
		}
	}
	out := make([]SegmentKind, len(t.segs))
	for i, seg := range t.segs {
		start := t.segStart[i]
		hasBlock, hasVar, hasText := false, false, false
		for j, r := range seg {
			off := start + j
			switch cover[off] {
			case 'b', 'c':
				hasBlock = true
			case 'v':
				hasVar = true
			default:
				if !pyIsSpace(r) {
					hasText = true
				}
			}
		}
		switch {
		case hasText:
			out[i] = SegText
		case hasVar:
			out[i] = SegExpr
		case hasBlock:
			out[i] = SegControl
		default:
			out[i] = SegEmpty
		}
	}
	return out
}

// SegmentTags is the block tags and comments of segment i written one after another,
// with the spaces between and around them left out. The DOCX renderer uses it to read a
// control paragraph or control row as its tags alone, so stray spaces in Word can't keep
// it in the output. ok is false unless the segment holds only block tags, comments and
// spaces, each tag inside the segment.
func (t *Template) SegmentTags(i int) (string, bool) {
	if i < zero || i >= len(t.segs) {
		return "", false
	}
	start := t.segStart[i]
	end := start + len(t.segs[i])
	var b strings.Builder
	pos := start
	for _, sp := range t.spans {
		if sp.end <= start || sp.start >= end {
			continue
		}
		if sp.kind == 'v' || sp.start < start {
			return "", false
		}
		e := sp.end
		for e > sp.start && pyIsSpace(rune(t.src[e-one])) {
			e--
		}
		if e > end || sp.start < pos || strings.TrimFunc(t.src[pos:sp.start], pyIsSpace) != "" {
			return "", false
		}
		b.WriteString(t.src[sp.start:e])
		pos = e
	}
	if b.Len() == zero || strings.TrimFunc(t.src[pos:end], pyIsSpace) != "" {
		return "", false
	}
	return b.String(), true
}

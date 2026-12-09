package tmpl

import (
	"strings"
)

// The parser follows Jinja2 3.1.2's grammar for the constructs PRD 12.3 lists. Anything
// else is refused with the tag and where it is. It keeps going after an error so that a
// check lists every problem, not only the first.

type parser struct {
	t       *Template
	toks    []token
	i       int
	errs    []*Error
	loops   int // for blocks the parser is inside
	ends    [][]string
	refused bool // a refused block tag was seen; its end tag is skipped quietly
	depth   int  // how deep the expression being read nests
	tooDeep bool // blocks nested past maxNesting; the rest of the template was skipped
}

// enter notes one more level of expression nesting and stops the parse past maxNesting,
// so a template of nothing but brackets can't exhaust the stack. Callers defer leave.
func (p *parser) enter() {
	p.depth++
	if p.depth > maxNesting {
		p.fail(p.cur().pos, nestingMsg)
	}
}

func (p *parser) leave() { p.depth-- }

// parseFail unwinds the parser to the nearest tag boundary after an error is recorded.
type parseFail struct{}

func (p *parser) cur() token { return p.toks[p.i] }

func (p *parser) look() token {
	if p.i+1 < len(p.toks) {
		return p.toks[p.i+1]
	}
	return p.toks[len(p.toks)-1]
}

func (p *parser) next() token {
	t := p.toks[p.i]
	if p.i < len(p.toks)-1 {
		p.i++
	}
	return t
}

func (p *parser) isOp(v string) bool {
	t := p.cur()
	return t.kind == tOp && t.val == v
}

func (p *parser) isName(v string) bool {
	t := p.cur()
	return t.kind == tName && t.val == v
}

func (p *parser) skipOp(v string) bool {
	if p.isOp(v) {
		p.next()
		return true
	}
	return false
}

func (p *parser) skipName(v string) bool {
	if p.isName(v) {
		p.next()
		return true
	}
	return false
}

func describe(t token) string {
	switch t.kind {
	case tName, tOp:
		return "'" + t.val + "'"
	case tString:
		return "a string"
	case tInt, tFloat:
		return "the number " + t.val
	case tVarEnd:
		return "the end of the {{ }}"
	case tBlockEnd:
		return "the end of the tag"
	}
	return t.kind.String()
}

// record notes an error without unwinding.
func (p *parser) record(kind ErrorKind, off int, tag, msg string) {
	p.errs = append(p.errs, p.t.newError(kind, off, tag, msg))
}

// fail records an error and unwinds to the enclosing guard.
func (p *parser) fail(off int, msg string) {
	p.record(KindSyntax, off, "", msg)
	panic(parseFail{})
}

func (p *parser) expectOp(v string) token {
	if !p.isOp(v) {
		p.fail(p.cur().pos, "expected '"+v+"', found "+describe(p.cur()))
	}
	return p.next()
}

func (p *parser) expectName() token {
	if p.cur().kind != tName {
		p.fail(p.cur().pos, "expected a name, found "+describe(p.cur()))
	}
	return p.next()
}

// skipTag moves past the end of the current tag.
func (p *parser) skipTag() {
	for {
		k := p.cur().kind
		if k == tEOF {
			return
		}
		p.next()
		if k == tBlockEnd || k == tVarEnd {
			return
		}
	}
}

// skipToEnd moves to the end of the current tag without consuming it.
func (p *parser) skipToEnd() {
	for {
		k := p.cur().kind
		if k == tEOF || k == tBlockEnd || k == tVarEnd {
			return
		}
		p.next()
	}
}

// guard runs f; after an error it skips the rest of the tag and reports false.
func (p *parser) guard(f func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, is := r.(parseFail); !is {
				panic(r)
			}
			p.skipToEnd()
			ok = false
		}
	}()
	f()
	return true
}

// endTag consumes the %} that closes a block tag (after an optional colon).
func (p *parser) endTag() int {
	p.skipOp(":")
	if p.cur().kind != tBlockEnd {
		p.record(KindSyntax, p.cur().pos, "", "expected the end of the tag, found "+describe(p.cur()))
		p.skipToEnd()
	}
	end := p.cur().end
	if p.cur().kind == tBlockEnd {
		p.next()
	}
	return end
}

func parseTokens(t *Template, toks []token) ([]Node, []*Error) {
	p := &parser{t: t, toks: toks}
	nodes, _ := p.subparse(nil)
	return nodes, p.errs
}

var blockEnds = map[string]string{"elif": "if", "else": "if or for", "endif": "if", "endfor": "for"}

func (p *parser) strayEnd(off int, name string) {
	p.record(KindSyntax, off, name, "{% "+name+" %} has no open {% "+blockEnds[name]+" %} to close")
}

// subparse reads nodes until a block tag whose name is in ends, or the end. When it stops
// at such a tag, the {% has been consumed and the current token is the tag's name.
func (p *parser) subparse(ends []string) ([]Node, string) {
	if len(p.ends) > maxNesting {
		// Too many open blocks: report it once and skip to the end, so the parse
		// doesn't recurse any deeper.
		if !p.tooDeep {
			p.tooDeep = true
			p.record(KindSyntax, p.cur().pos, "", nestingMsg)
		}
		p.i = len(p.toks) - 1
		return nil, ""
	}
	p.ends = append(p.ends, ends)
	defer func() { p.ends = p.ends[:len(p.ends)-1] }()
	var body []Node
	for {
		t := p.cur()
		switch t.kind {
		case tEOF:
			return body, ""
		case tData:
			p.next()
			body = append(body, &TextNode{Span: Span{t.pos, t.end}, Text: t.val})
		case tSlot:
			p.next()
			body = append(body, &SlotNode{Span: Span{t.pos, t.end}, Name: t.val})
		case tVarBegin:
			p.next()
			var x Expr
			if p.guard(func() {
				x = p.parseTuple(true, nil, false)
				if p.cur().kind != tVarEnd {
					p.fail(p.cur().pos, "expected the end of the {{ }}, found "+describe(p.cur()))
				}
			}) {
				end := p.next().end
				body = append(body, &OutputNode{Span: Span{t.pos, end}, X: x})
			} else {
				p.skipTag()
			}
		case tBlockBegin:
			n := p.look()
			if n.kind == tName {
				if contains(ends, n.val) {
					p.next()
					return body, n.val
				}
				if _, isEnd := blockEnds[n.val]; isEnd {
					if p.enclosingWants(n.val) {
						return body, ""
					}
					p.next()
					p.strayEnd(t.pos, n.val)
					p.next()
					p.endTag()
					continue
				}
			}
			p.next()
			if node := p.parseStatement(t.pos); node != nil {
				body = append(body, node)
			}
		default:
			p.next()
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// enclosingWants reports whether a block outside the current one ends at name.
func (p *parser) enclosingWants(name string) bool {
	for _, e := range p.ends[:len(p.ends)-1] {
		if contains(e, name) {
			return true
		}
	}
	return false
}

// refusedTags are Jinja2 tags the language leaves out.
var refusedTags = map[string]string{
	"macro": "macros", "call": "call blocks", "include": "includes", "extends": "extends",
	"import": "imports", "from": "imports", "block": "template blocks", "filter": "filter blocks",
	"with": "with blocks", "autoescape": "autoescape blocks", "raw": "raw blocks",
	"print": "the print tag", "do": "the do tag", "break": "break", "continue": "continue",
	"trans": "trans blocks", "pluralize": "trans blocks",
}

var refusedEnds = map[string]bool{
	"endmacro": true, "endcall": true, "endblock": true, "endfilter": true, "endwith": true,
	"endautoescape": true, "endraw": true, "endset": true, "endtrans": true,
}

const supportedTags = "Templates can use if, elif, else, for, set and comments."

func (p *parser) parseStatement(open int) Node {
	t := p.cur()
	if t.kind != tName {
		p.record(KindSyntax, t.pos, "", "a tag name is missing after {%")
		p.skipTag()
		return nil
	}
	switch t.val {
	case "if":
		return p.parseIf(open)
	case "for":
		return p.parseFor(open)
	case "set":
		return p.parseSet(open)
	}
	if what, ok := refusedTags[t.val]; ok {
		p.record(KindRefused, open, t.val, "{% "+t.val+" %} isn't supported: "+what+" aren't part of the template language. "+supportedTags)
		p.refused = true
		p.skipTag()
		return nil
	}
	if refusedEnds[t.val] && p.refused {
		p.skipTag()
		return nil
	}
	p.record(KindRefused, open, t.val, "{% "+t.val+" %} isn't a tag the template language knows. "+supportedTags)
	p.skipTag()
	return nil
}

func (p *parser) parseIf(open int) Node {
	n := &IfNode{}
	n.Start = open
	tagOpen := open
	p.next() // if
	for {
		var cond Expr
		p.guard(func() { cond = p.parseTuple(false, nil, false) })
		end := p.endTag()
		br := IfBranch{Tag: Span{tagOpen, end}, Cond: cond}
		body, stop := p.subparse([]string{"elif", "else", "endif"})
		br.Body = body
		n.Branches = append(n.Branches, br)
		switch stop {
		case "elif":
			tagOpen = p.toks[p.i-1].pos
			p.next()
			continue
		case "else":
			elseOpen := p.toks[p.i-1].pos
			p.next()
			end := p.endTag()
			n.ElseTag = &Span{elseOpen, end}
			body, stop := p.subparse([]string{"endif"})
			n.Else = body
			if stop != "endif" {
				return p.unclosed(n, open, "if", "endif")
			}
		case "endif":
		default:
			return p.unclosed(n, open, "if", "endif")
		}
		endOpen := p.toks[p.i-1].pos
		p.next()
		end = p.endTag()
		n.EndTag = Span{endOpen, end}
		n.End = end
		return n
	}
}

// unclosed reports a block with no end tag and keeps what was read.
func (p *parser) unclosed(n Node, open int, tag, end string) Node {
	if p.tooDeep {
		return n
	}
	if p.cur().kind == tEOF {
		p.record(KindSyntax, open, tag, "this {% "+tag+" %} has no {% "+end+" %}")
		return n
	}
	// Stopped at another block's end tag: this block is missing its own end.
	p.record(KindSyntax, open, tag, "this {% "+tag+" %} has no {% "+end+" %} before {% "+p.look().val+" %}")
	return n
}

func (p *parser) parseFor(open int) Node {
	n := &ForNode{}
	n.Start = open
	p.next() // for
	p.guard(func() {
		for {
			if len(n.Targets) > 0 {
				p.expectOp(",")
				if p.isName("in") {
					break
				}
			}
			n.Targets = append(n.Targets, p.expectName().val)
			if !p.isOp(",") {
				break
			}
		}
		if !p.isName("in") {
			p.fail(p.cur().pos, "expected 'in' in the for tag, found "+describe(p.cur()))
		}
		p.next()
		n.Iter = p.parseTuple(false, []string{"recursive"}, false)
		if p.isName("if") {
			p.record(KindRefused, p.cur().pos, "for", "a for tag can't filter with if; put an if block inside the loop")
			p.skipToEnd()
		} else if p.isName("recursive") {
			p.record(KindRefused, p.cur().pos, "for", "recursive loops aren't supported")
			p.skipToEnd()
		}
	})
	end := p.endTag()
	n.Tag = Span{open, end}
	p.loops++
	body, stop := p.subparse([]string{"endfor", "else"})
	p.loops--
	n.Body = body
	if stop == "else" {
		elseOpen := p.toks[p.i-1].pos
		p.next()
		e := p.endTag()
		n.ElseTag = &Span{elseOpen, e}
		n.Else, stop = p.subparse([]string{"endfor"})
	}
	if stop != "endfor" {
		return p.unclosed(n, open, "for", "endfor")
	}
	endOpen := p.toks[p.i-1].pos
	p.next()
	end = p.endTag()
	n.EndTag = Span{endOpen, end}
	n.End = end
	return n
}

func (p *parser) parseSet(open int) Node {
	n := &SetNode{}
	n.Start = open
	p.next() // set
	ok := p.guard(func() {
		if p.cur().kind == tName && p.look().kind == tOp && p.look().val == "." {
			n.Targets = []string{p.next().val}
			p.next()
			n.NSAttr = p.expectName().val
		} else {
			for {
				if len(n.Targets) > 0 {
					p.expectOp(",")
					if p.isOp("=") {
						break
					}
				}
				t := p.expectName()
				switch t.val {
				case "true", "false", "none", "True", "False", "None":
					p.fail(t.pos, "can't assign to "+t.val)
				}
				n.Targets = append(n.Targets, t.val)
				if !p.isOp(",") {
					break
				}
			}
		}
		if !p.isOp("=") {
			p.record(KindRefused, open, "set", "a {% set %} block with {% endset %} isn't supported; use {% set name = value %}")
			p.refused = true
			p.skipToEnd()
			n = nil
			return
		}
		p.next()
		n.Value = p.parseTuple(true, nil, false)
	})
	end := p.endTag()
	if !ok || n == nil {
		return nil
	}
	n.End = end
	return n
}

// parseTuple parses an expression, or several separated by commas as a tuple.
func (p *parser) parseTuple(condexpr bool, extraEnds []string, explicitParens bool) Expr {
	start := p.cur().pos
	var items []Expr
	isTuple := false
	for {
		if len(items) > 0 {
			p.expectOp(",")
		}
		if p.tupleEnd(extraEnds) {
			break
		}
		items = append(items, p.parseExpression(condexpr))
		if p.isOp(",") {
			isTuple = true
		} else {
			break
		}
	}
	if !isTuple {
		if len(items) > 0 {
			return items[0]
		}
		if !explicitParens {
			p.fail(p.cur().pos, "expected an expression, found "+describe(p.cur()))
		}
	}
	return &TupleLit{Span: Span{start, p.prevEnd()}, Items: items}
}

func (p *parser) prevEnd() int {
	if p.i == zero {
		return zero
	}
	return p.toks[p.i-1].end
}

func (p *parser) tupleEnd(extra []string) bool {
	t := p.cur()
	if t.kind == tVarEnd || t.kind == tBlockEnd || (t.kind == tOp && t.val == ")") {
		return true
	}
	if t.kind == tName {
		for _, e := range extra {
			if t.val == e {
				return true
			}
		}
	}
	return false
}

func (p *parser) parseExpression(condexpr bool) Expr {
	if condexpr {
		return p.parseCondexpr()
	}
	return p.parseOr()
}

func (p *parser) parseCondexpr() Expr {
	defer p.leave()
	p.enter()
	start := p.cur().pos
	x := p.parseOr()
	for p.skipName("if") {
		cond := p.parseOr()
		var els Expr
		if p.skipName("else") {
			els = p.parseCondexpr()
		}
		x = &CondExpr{Span: Span{start, p.prevEnd()}, Cond: cond, Then: x, Else: els}
	}
	return x
}

func (p *parser) parseOr() Expr {
	start := p.cur().pos
	x := p.parseAnd()
	for p.skipName("or") {
		y := p.parseAnd()
		x = &Binary{Span: Span{start, p.prevEnd()}, Op: "or", X: x, Y: y}
	}
	return x
}

func (p *parser) parseAnd() Expr {
	start := p.cur().pos
	x := p.parseNot()
	for p.skipName("and") {
		y := p.parseNot()
		x = &Binary{Span: Span{start, p.prevEnd()}, Op: "and", X: x, Y: y}
	}
	return x
}

func (p *parser) parseNot() Expr {
	defer p.leave()
	p.enter()
	if p.isName("not") {
		start := p.next().pos
		x := p.parseNot()
		return &Unary{Span: Span{start, p.prevEnd()}, Op: "not", X: x}
	}
	return p.parseCompare()
}

var compareOps = map[string]bool{"==": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true}

func (p *parser) parseCompare() Expr {
	start := p.cur().pos
	x := p.parseMath1()
	var ops []CompareOp
	for {
		t := p.cur()
		switch {
		case t.kind == tOp && compareOps[t.val]:
			p.next()
			ops = append(ops, CompareOp{Op: t.val, Y: p.parseMath1()})
		case p.isName("in"):
			p.next()
			ops = append(ops, CompareOp{Op: "in", Y: p.parseMath1()})
		case p.isName("not") && p.look().kind == tName && p.look().val == "in":
			p.next()
			p.next()
			ops = append(ops, CompareOp{Op: "not in", Y: p.parseMath1()})
		default:
			if len(ops) == 0 {
				return x
			}
			return &Compare{Span: Span{start, p.prevEnd()}, X: x, Ops: ops}
		}
	}
}

func (p *parser) parseMath1() Expr {
	start := p.cur().pos
	x := p.parseConcat()
	for p.isOp("+") || p.isOp("-") {
		op := p.next().val
		y := p.parseConcat()
		x = &Binary{Span: Span{start, p.prevEnd()}, Op: op, X: x, Y: y}
	}
	return x
}

func (p *parser) parseConcat() Expr {
	start := p.cur().pos
	items := []Expr{p.parseMath2()}
	for p.skipOp("~") {
		items = append(items, p.parseMath2())
	}
	if len(items) == one {
		return items[0]
	}
	return &Concat{Span: Span{start, p.prevEnd()}, Items: items}
}

func (p *parser) parseMath2() Expr {
	start := p.cur().pos
	x := p.parsePow()
	for p.isOp("*") || p.isOp("/") || p.isOp("//") || p.isOp("%") {
		op := p.next().val
		y := p.parsePow()
		x = &Binary{Span: Span{start, p.prevEnd()}, Op: op, X: x, Y: y}
	}
	return x
}

func (p *parser) parsePow() Expr {
	start := p.cur().pos
	x := p.parseUnary(true)
	for p.isOp("**") {
		// PRD 12.3 lists + - * / // and %; DocForge's templates never raise to a power.
		p.record(KindRefused, p.next().pos, "**", "the ** operator isn't supported; templates can use + - * / // and %")
		y := p.parseUnary(true)
		x = &Binary{Span: Span{start, p.prevEnd()}, Op: "**", X: x, Y: y}
	}
	return x
}

func (p *parser) parseUnary(withFilter bool) Expr {
	defer p.leave()
	p.enter()
	start := p.cur().pos
	var x Expr
	switch {
	case p.isOp("-"):
		p.next()
		x = &Unary{Op: "-", X: p.parseUnary(false)}
		x.(*Unary).Span = Span{start, p.prevEnd()}
	case p.isOp("+"):
		p.next()
		x = &Unary{Op: "+", X: p.parseUnary(false)}
		x.(*Unary).Span = Span{start, p.prevEnd()}
	default:
		x = p.parsePrimary()
	}
	x = p.parsePostfix(x, start)
	if withFilter {
		x = p.parseFilterExpr(x, start)
	}
	return x
}

func (p *parser) parsePrimary() Expr {
	t := p.cur()
	sp := Span{t.pos, t.end}
	switch t.kind {
	case tName:
		p.next()
		switch t.val {
		case "true", "True":
			return &Const{Span: sp, Value: true}
		case "false", "False":
			return &Const{Span: sp, Value: false}
		case "none", "None":
			return &Const{Span: sp, Value: None}
		}
		return &Name{Span: sp, Name: t.val}
	case tString:
		p.next()
		s := t.val
		for p.cur().kind == tString {
			s += p.next().val
		}
		return &Const{Span: Span{t.pos, p.prevEnd()}, Value: s}
	case tInt:
		p.next()
		return &Const{Span: sp, Value: t.ival}
	case tFloat:
		p.next()
		return &Const{Span: sp, Value: t.fval}
	case tOp:
		switch t.val {
		case "(":
			p.next()
			x := p.parseTuple(true, nil, true)
			p.expectOp(")")
			if tl, ok := x.(*TupleLit); ok {
				tl.Span = Span{t.pos, p.prevEnd()}
			}
			return x
		case "[":
			p.next()
			var items []Expr
			for !p.isOp("]") {
				if len(items) > 0 {
					p.expectOp(",")
				}
				if p.isOp("]") {
					break
				}
				items = append(items, p.parseExpression(true))
			}
			p.expectOp("]")
			return &ListLit{Span: Span{t.pos, p.prevEnd()}, Items: items}
		case "{":
			p.record(KindRefused, t.pos, "{", "dictionary literals such as {'a': 1} aren't part of the template language")
			panic(parseFail{})
		}
	}
	p.fail(t.pos, "unexpected "+describe(t))
	return nil
}

func (p *parser) parsePostfix(x Expr, start int) Expr {
	for {
		switch {
		case p.isOp(".") || p.isOp("["):
			x = p.parseSubscript(x, start)
		case p.isOp("("):
			x = p.parseCall(x, start)
		default:
			return x
		}
	}
}

func (p *parser) parseFilterExpr(x Expr, start int) Expr {
	for {
		switch {
		case p.isOp("|"):
			x = p.parseFilter(x, start)
		case p.isName("is"):
			x = p.parseTest(x, start)
		case p.isOp("("):
			x = p.parseCall(x, start)
		default:
			return x
		}
	}
}

// loopAttrs are the loop variables PRD 12.3 lists.
var loopAttrs = map[string]bool{"index": true, "index0": true, "first": true, "last": true, "length": true}

func (p *parser) parseSubscript(x Expr, start int) Expr {
	t := p.next()
	if t.val == "." {
		a := p.cur()
		p.next()
		switch a.kind {
		case tName:
			if n, ok := x.(*Name); ok && n.Name == "loop" && p.loops > zero && !loopAttrs[a.val] {
				p.record(KindRefused, a.pos, "loop."+a.val, "loop."+a.val+" isn't supported; use loop.index, loop.index0, loop.first, loop.last or loop.length")
			}
			return &Getattr{Span: Span{start, p.prevEnd()}, X: x, Attr: a.val}
		case tInt:
			return &Getitem{Span: Span{start, p.prevEnd()}, X: x, Index: &Const{Span: Span{a.pos, a.end}, Value: a.ival}}
		}
		p.fail(a.pos, "expected a name or number after '.', found "+describe(a))
	}
	var args []Expr
	for !p.isOp("]") {
		if len(args) > 0 {
			p.expectOp(",")
		}
		args = append(args, p.parseSubscribed())
	}
	p.expectOp("]")
	var idx Expr
	if len(args) == one {
		idx = args[0]
	} else {
		idx = &TupleLit{Span: Span{t.pos, p.prevEnd()}, Items: args}
	}
	return &Getitem{Span: Span{start, p.prevEnd()}, X: x, Index: idx}
}

func (p *parser) parseSubscribed() Expr {
	start := p.cur().pos
	var parts [3]Expr
	if p.isOp(":") {
		p.next()
	} else {
		x := p.parseExpression(true)
		if !p.isOp(":") {
			return x
		}
		p.next()
		parts[0] = x
	}
	if !p.isOp(":") && !p.isOp("]") && !p.isOp(",") {
		parts[one] = p.parseExpression(true)
	}
	if p.skipOp(":") {
		if !p.isOp("]") && !p.isOp(",") {
			parts[two] = p.parseExpression(true)
		}
	}
	return &SliceExpr{Span: Span{start, p.prevEnd()}, Start: parts[0], Stop: parts[one], Step: parts[two]}
}

func (p *parser) parseCallArgs() ([]Expr, []Kwarg) {
	open := p.expectOp("(")
	var args []Expr
	var kwargs []Kwarg
	needComma := false
	for !p.isOp(")") {
		if needComma {
			p.expectOp(",")
			if p.isOp(")") {
				break
			}
		}
		switch {
		case p.isOp("*") || p.isOp("**"):
			p.record(KindRefused, p.cur().pos, p.cur().val, "*args and **kwargs aren't supported in calls")
			panic(parseFail{})
		case p.cur().kind == tName && p.look().kind == tOp && p.look().val == "=":
			key := p.next().val
			p.next()
			kwargs = append(kwargs, Kwarg{Name: key, Value: p.parseExpression(true)})
		default:
			if len(kwargs) > 0 {
				p.fail(open.pos, "a positional argument can't follow a keyword argument")
			}
			args = append(args, p.parseExpression(true))
		}
		needComma = true
	}
	p.expectOp(")")
	return args, kwargs
}

// allowedMethods are the string methods PRD 12.3 lists.
var allowedMethods = map[string]bool{
	"split": true, "strip": true, "upper": true, "lower": true, "title": true,
	"capitalize": true, "replace": true, "startswith": true, "endswith": true,
}

func (p *parser) parseCall(x Expr, start int) Expr {
	callPos := p.cur().pos
	args, kwargs := p.parseCallArgs()
	c := &Call{Span: Span{start, p.prevEnd()}, Fn: x, Args: args, Kwargs: kwargs}
	switch f := x.(type) {
	case *Getattr:
		if allowedMethods[f.Attr] {
			return c
		}
		p.record(KindRefused, callPos, "."+f.Attr+"()", "the method ."+f.Attr+"() isn't supported; templates can call .split(), .strip(), .upper(), .lower(), .title(), .capitalize(), .replace(), .startswith() and .endswith()")
		return c
	case *Name:
		if f.Name == "namespace" {
			return c
		}
		p.record(KindRefused, callPos, f.Name+"()", f.Name+"() isn't something templates can call; the only function is namespace()")
		return c
	}
	p.record(KindRefused, callPos, "()", "only string methods and namespace() can be called in templates")
	return c
}

func (p *parser) parseFilter(x Expr, start int) Expr {
	p.next() // |
	t := p.expectName()
	name := t.val
	for p.isOp(".") {
		p.next()
		name += "." + p.expectName().val
	}
	var args []Expr
	var kwargs []Kwarg
	if p.isOp("(") {
		args, kwargs = p.parseCallArgs()
	}
	if _, ok := filters[name]; !ok {
		p.record(KindRefused, t.pos, "|"+name, "the filter "+name+" isn't supported. Filters templates can use: "+filterList())
	}
	return &Filter{Span: Span{start, p.prevEnd()}, X: x, Name: name, Args: args, Kwargs: kwargs}
}

// isTests are the tests PRD 12.3 lists for "is".
var isTests = map[string]bool{"defined": true, "undefined": true, "none": true}

func (p *parser) parseTest(x Expr, start int) Expr {
	p.next() // is
	neg := p.skipName("not")
	t := p.expectName()
	name := t.val
	for p.isOp(".") {
		p.next()
		name += "." + p.expectName().val
	}
	var args []Expr
	c := p.cur()
	switch {
	case p.isOp("("):
		var kw []Kwarg
		args, kw = p.parseCallArgs()
		if len(kw) > 0 {
			p.fail(c.pos, "tests don't take keyword arguments")
		}
	case (c.kind == tName || c.kind == tString || c.kind == tInt || c.kind == tFloat || (c.kind == tOp && (c.val == "(" || c.val == "[" || c.val == "{"))) &&
		!(c.kind == tName && (c.val == "else" || c.val == "or" || c.val == "and")):
		if c.kind == tName && c.val == "is" {
			p.fail(c.pos, "you can't chain tests with is")
		}
		a := p.parsePrimary()
		a = p.parsePostfix(a, c.pos)
		args = []Expr{a}
	}
	if !isTests[name] {
		p.record(KindRefused, t.pos, "is "+name, "the test \"is "+name+"\" isn't supported; templates can use is defined, is not defined and is none")
	}
	return &Test{Span: Span{start, p.prevEnd()}, X: x, Name: name, Args: args, Negated: neg}
}

func filterList() string {
	return strings.Join(filterNames(), ", ")
}

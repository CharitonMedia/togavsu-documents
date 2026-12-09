package tmpl

import (
	"math"
	"strings"
	"unicode/utf8"
)

// scope holds variables set in one frame. A for loop's body gets a new scope on every
// pass, whose parent is the scope the loop is in: names set inside a loop don't leak
// out of it, and each pass starts from the outer values, as in Jinja2. An if block
// doesn't make a scope.
type scope struct {
	vars   map[string]Value
	parent *scope
}

type evaluator struct {
	t     *Template
	ctx   map[string]Value
	scope *scope
	out   []Piece
	// work and outSize count toward maxWork and maxOutputSize (limits.go).
	work    int64
	outSize int64
}

func (ev *evaluator) lookup(name string) (Value, bool) {
	for s := ev.scope; s != nil; s = s.parent {
		if v, ok := s.vars[name]; ok {
			return v, true
		}
	}
	if v, ok := ev.ctx[name]; ok {
		return v, true
	}
	if name == "namespace" {
		return &builtin{name: "namespace"}, true
	}
	return nil, false
}

// place turns an evaluation error into an *Error at a source offset.
func (ev *evaluator) place(err error, off int) error {
	pe, ok := err.(*pyError)
	if !ok {
		return err
	}
	e := ev.t.newError(pe.kind, off, pe.tag, pe.msg)
	e.Name = pe.name
	if pe.kind == KindUndefined && pe.name != "" {
		e.Msg = "\"" + pe.name + "\" isn't defined, so the document can't be made"
		if strings.Contains(pe.msg, "(") {
			e.Msg += " (" + pe.msg[strings.Index(pe.msg, "(")+1:]
		}
	}
	return e
}

func (ev *evaluator) render(nodes []Node) error {
	for _, n := range nodes {
		if err := ev.renderNode(n); err != nil {
			return err
		}
	}
	return nil
}

func (ev *evaluator) renderNode(n Node) error {
	switch x := n.(type) {
	case *TextNode:
		return ev.emitText(x.Start, x.Text)
	case *OutputNode:
		v, err := ev.eval(x.X)
		if err != nil {
			return err
		}
		s, err := toStr(v)
		if err != nil {
			return ev.place(err, spanOf(x.X).Start)
		}
		return ev.emit(Piece{Kind: PieceValue, Text: s, Pos: ev.t.position(x.Start)})
	case *SlotNode:
		return ev.t.newError(KindRuntime, x.Start, "slot:"+x.Name, "the slot "+x.Name+" wasn't filled before rendering")
	case *IfNode:
		for _, br := range x.Branches {
			if br.Cond == nil {
				return ev.t.newError(KindSyntax, br.Tag.Start, "if", "this if tag couldn't be read")
			}
			v, err := ev.eval(br.Cond)
			if err != nil {
				return err
			}
			ok, err := truth(v)
			if err != nil {
				return ev.place(err, spanOf(br.Cond).Start)
			}
			if ok {
				return ev.render(br.Body)
			}
		}
		return ev.render(x.Else)
	case *ForNode:
		return ev.renderFor(x)
	case *SetNode:
		return ev.renderSet(x)
	}
	return nil
}

func (ev *evaluator) renderFor(x *ForNode) error {
	if x.Iter == nil || len(x.Targets) == 0 {
		return ev.t.newError(KindSyntax, x.Start, "for", "this for tag couldn't be read")
	}
	v, err := ev.eval(x.Iter)
	if err != nil {
		return err
	}
	items, err := iterate(v)
	if err == nil {
		err = ev.spend(int64(len(items)))
	}
	if err != nil {
		return ev.place(err, spanOf(x.Iter).Start)
	}
	outer := ev.scope
	defer func() { ev.scope = outer }()
	if len(items) == 0 {
		ev.scope = &scope{vars: map[string]Value{}, parent: outer}
		return ev.render(x.Else)
	}
	for i, it := range items {
		if err := ev.spend(evalCost); err != nil {
			return ev.place(err, x.Start)
		}
		ev.scope = &scope{vars: map[string]Value{}, parent: outer}
		if err := ev.assign(x.Targets, it, x.Start); err != nil {
			return err
		}
		ev.scope.vars["loop"] = &loopVal{index0: i, length: len(items)}
		if err := ev.render(x.Body); err != nil {
			return err
		}
	}
	return nil
}

// assign binds names in the current scope, unpacking when there are several.
func (ev *evaluator) assign(names []string, v Value, off int) error {
	if len(names) == one {
		ev.scope.vars[names[0]] = v
		return nil
	}
	items, err := iterate(v)
	if err != nil {
		return ev.place(err, off)
	}
	if len(items) != len(names) {
		return ev.place(typeErr("expected %d values to unpack, got %d", len(names), len(items)), off)
	}
	for i, n := range names {
		ev.scope.vars[n] = items[i]
	}
	return nil
}

func (ev *evaluator) renderSet(x *SetNode) error {
	v, err := ev.eval(x.Value)
	if err != nil {
		return err
	}
	if x.NSAttr != "" {
		obj, _ := ev.lookup(x.Targets[0])
		ns, ok := obj.(*Namespace)
		if !ok {
			return ev.place(typeErr("can't set %s.%s: %s isn't a namespace()", x.Targets[0], x.NSAttr, x.Targets[0]), x.Start)
		}
		if _, isNS := v.(*Namespace); isNS {
			return ev.place(namespaceInside(), spanOf(x.Value).Start)
		}
		ns.attrs.Set(x.NSAttr, v)
		// Weigh the namespace after the change, so it can never hold itself or grow
		// past the size a value may have.
		if err := ev.spendOnBuilt(ns); err != nil {
			return ev.place(err, x.Start)
		}
		return nil
	}
	return ev.assign(x.Targets, v, x.Start)
}

// eval evaluates an expression; errors carry the innermost expression's place.
func (ev *evaluator) eval(e Expr) (Value, error) {
	v, err := ev.eval1(e)
	if err == nil {
		err = ev.account(e, v)
	}
	if err != nil {
		return nil, ev.place(err, spanOf(e).Start)
	}
	return v, nil
}

// account counts an expression toward maxWork. A value the expression built (text, a
// list, a namespace) is checked against maxValueSize and counted by its size; reading
// a name, an attribute or an item builds nothing, so it counts only evalCost.
func (ev *evaluator) account(e Expr, v Value) error {
	if err := ev.spend(evalCost); err != nil {
		return err
	}
	switch e.(type) {
	case *Const, *Name, *Getattr, *Getitem, *CondExpr:
		return nil
	}
	return ev.spendOnBuilt(v)
}

func (ev *evaluator) evalAll(es []Expr) ([]Value, error) {
	out := make([]Value, len(es))
	for i, e := range es {
		v, err := ev.eval(e)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (ev *evaluator) evalKwargs(kws []Kwarg) (map[string]Value, error) {
	out := map[string]Value{}
	for _, kw := range kws {
		v, err := ev.eval(kw.Value)
		if err != nil {
			return nil, err
		}
		out[kw.Name] = v
	}
	return out, nil
}

func (ev *evaluator) eval1(e Expr) (Value, error) {
	switch x := e.(type) {
	case *Const:
		return x.Value, nil
	case *Name:
		if v, ok := ev.lookup(x.Name); ok {
			return v, nil
		}
		return &Undefined{Name: x.Name}, nil
	case *ListLit:
		items, err := ev.evalAll(x.Items)
		return List(items), err
	case *TupleLit:
		items, err := ev.evalAll(x.Items)
		return Tuple(items), err
	case *Getattr:
		obj, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		return getAttrPath(obj, x.Attr, pathOf(x))
	case *Getitem:
		obj, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		if s, ok := obj.(string); ok {
			// Indexing or slicing text reads through it.
			if err := ev.spend(int64(len(s))); err != nil {
				return nil, err
			}
		}
		if sl, ok := x.Index.(*SliceExpr); ok {
			return ev.slice(obj, sl)
		}
		key, err := ev.eval(x.Index)
		if err != nil {
			return nil, err
		}
		v, err := getItem(obj, key)
		if u, ok := v.(*Undefined); ok && err == nil && u.Name == "" {
			u.Name = pathOf(x)
		}
		return v, err
	case *Unary:
		v, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		if x.Op == "not" {
			t, err := truth(v)
			return !t, err
		}
		return unop(x.Op, v)
	case *Binary:
		return ev.binary(x)
	case *Concat:
		parts := make([]string, len(x.Items))
		total := int64(zero)
		for i, it := range x.Items {
			v, err := ev.eval(it)
			if err != nil {
				return nil, err
			}
			s, err := toStr(v)
			if err == nil {
				total += int64(len(s))
				err = checkSize(total)
			}
			if err != nil {
				return nil, ev.place(err, spanOf(it).Start)
			}
			parts[i] = s
		}
		return strings.Join(parts, ""), nil
	case *Compare:
		left, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		for _, op := range x.Ops {
			right, err := ev.eval(op.Y)
			if err != nil {
				return nil, err
			}
			// Comparing reads through both sides.
			if err := ev.spendOn(left); err != nil {
				return nil, err
			}
			if err := ev.spendOn(right); err != nil {
				return nil, err
			}
			ok, err := compare(op.Op, left, right)
			if err != nil {
				return nil, err
			}
			if !ok {
				return false, nil
			}
			left = right
		}
		return true, nil
	case *CondExpr:
		c, err := ev.eval(x.Cond)
		if err != nil {
			return nil, err
		}
		t, err := truth(c)
		if err != nil {
			return nil, ev.place(err, spanOf(x.Cond).Start)
		}
		if t {
			return ev.eval(x.Then)
		}
		if x.Else == nil {
			return &Undefined{Lenient: true, Hint: "the inline if evaluated to false and has no else"}, nil
		}
		return ev.eval(x.Else)
	case *Filter:
		v, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		args, err := ev.evalAll(x.Args)
		if err != nil {
			return nil, err
		}
		kw, err := ev.evalKwargs(x.Kwargs)
		if err != nil {
			return nil, err
		}
		// A filter may read through its value and arguments.
		for _, a := range append([]Value{v}, args...) {
			if err := ev.spendOn(a); err != nil {
				return nil, err
			}
		}
		return ev.callFilter(x.Name, v, args, kw)
	case *Test:
		v, err := ev.eval(x.X)
		if err != nil {
			return nil, err
		}
		args, err := ev.evalAll(x.Args)
		if err != nil {
			return nil, err
		}
		tf, ok := selectTests[x.Name]
		if !ok || !isTests[x.Name] {
			return nil, &pyError{kind: KindRefused, msg: "the test is " + x.Name + " isn't supported", tag: "is " + x.Name}
		}
		r, err := tf(v, args)
		if err != nil {
			return nil, err
		}
		return r != x.Negated, nil
	case *Call:
		return ev.call(x)
	case *SliceExpr:
		return nil, typeErr("a slice can only be used inside [ ]")
	}
	return nil, typeErr("this expression can't be evaluated")
}

func compare(op string, a, b Value) (bool, error) {
	switch op {
	case "==":
		return pyEq(a, b)
	case "!=":
		eq, err := pyEq(a, b)
		return !eq, err
	case "in":
		return pyContains(a, b)
	case "not in":
		in, err := pyContains(a, b)
		return !in, err
	}
	return pyCompare(op, a, b)
}

func (ev *evaluator) binary(x *Binary) (Value, error) {
	a, err := ev.eval(x.X)
	if err != nil {
		return nil, err
	}
	switch x.Op {
	case "and":
		t, err := truth(a)
		if err != nil {
			return nil, ev.place(err, spanOf(x.X).Start)
		}
		if !t {
			return a, nil
		}
		return ev.eval(x.Y)
	case "or":
		t, err := truth(a)
		if err != nil {
			return nil, ev.place(err, spanOf(x.X).Start)
		}
		if t {
			return a, nil
		}
		return ev.eval(x.Y)
	}
	b, err := ev.eval(x.Y)
	if err != nil {
		return nil, err
	}
	return binop(x.Op, a, b)
}

// getAttrPath is Jinja2's getattr: the attribute, then the item of that name.
func getAttrPath(obj Value, attr, path string) (Value, error) {
	v, err := getAttr(obj, attr)
	if u, ok := v.(*Undefined); ok && err == nil && u.Name == "" {
		u.Name = path
		if u.Name == "" {
			u.Name = attr
		}
	}
	return v, err
}

func noAttr(obj Value, attr string) *Undefined {
	return &Undefined{Hint: "'" + typeName(obj) + " object' has no attribute '" + attr + "'"}
}

func getAttr(obj Value, attr string) (Value, error) {
	switch x := obj.(type) {
	case *Undefined:
		return nil, undefErr(x)
	case *Dict:
		if v, ok := x.Get(attr); ok {
			return v, nil
		}
	case *Namespace:
		if v, ok := x.attrs.Get(attr); ok {
			return v, nil
		}
	case *loopVal:
		switch attr {
		case "index":
			return int64(x.index0 + 1), nil
		case "index0":
			return int64(x.index0), nil
		case "first":
			return x.index0 == zero, nil
		case "last":
			return x.index0 == x.length-1, nil
		case "length":
			return int64(x.length), nil
		}
	case string:
		if allowedMethods[attr] {
			return &method{recv: x, name: attr}, nil
		}
	}
	return noAttr(obj, attr), nil
}

// getItem is Jinja2's getitem: the item, then the attribute of that name.
func getItem(obj Value, key Value) (Value, error) {
	if u, ok := obj.(*Undefined); ok {
		return nil, undefErr(u)
	}
	switch x := obj.(type) {
	case *Dict:
		if u, ok := key.(*Undefined); ok && !u.Lenient {
			return nil, undefErr(u)
		}
		if s, ok := key.(string); ok {
			if v, ok := x.Get(s); ok {
				return v, nil
			}
		}
	case List, Tuple, string:
		if i, ok := asInt(key); ok {
			var n int
			var get func(int) Value
			switch y := x.(type) {
			case List:
				n, get = len(y), func(i int) Value { return y[i] }
			case Tuple:
				n, get = len(y), func(i int) Value { return y[i] }
			case string:
				rs := []rune(y)
				n, get = len(rs), func(i int) Value { return string(rs[i]) }
			}
			if i < zero {
				i += int64(n)
			}
			if i >= zero && i < int64(n) {
				return get(int(i)), nil
			}
			return &Undefined{Hint: "the list has no item " + itoa(i)}, nil
		}
	}
	if s, ok := key.(string); ok {
		return getAttr(obj, s)
	}
	r, _ := repr(key)
	return &Undefined{Hint: "'" + typeName(obj) + " object' has no item " + r}, nil
}

func (ev *evaluator) slice(obj Value, sl *SliceExpr) (Value, error) {
	var parts [3]Value
	for i, e := range []Expr{sl.Start, sl.Stop, sl.Step} {
		if e == nil {
			parts[i] = None
			continue
		}
		v, err := ev.eval(e)
		if err != nil {
			return nil, err
		}
		parts[i] = v
	}
	if u, ok := obj.(*Undefined); ok {
		return nil, undefErr(u)
	}
	var n int
	switch x := obj.(type) {
	case List:
		n = len(x)
	case Tuple:
		n = len(x)
	case string:
		n = utf8.RuneCountInString(x)
	default:
		return &Undefined{Hint: "'" + typeName(obj) + "' object can't be sliced"}, nil
	}
	idx := [3]int64{}
	given := [3]bool{}
	for i, p := range parts {
		if _, isNone := p.(NoneType); isNone {
			continue
		}
		v, ok := asInt(p)
		if !ok {
			return &Undefined{Hint: "slice indices must be whole numbers"}, nil
		}
		idx[i], given[i] = v, true
	}
	step := int64(one)
	if given[two] {
		step = idx[two]
		if step == zero {
			return nil, typeErr("slice step cannot be zero")
		}
	}
	ln := int64(n)
	clamp := func(v int64, isStart bool) int64 {
		if v < zero {
			v += ln
			if v < zero {
				if step < zero {
					return -1
				}
				return zero
			}
		} else if v >= ln {
			if step < zero {
				return ln - 1
			}
			return ln
		}
		return v
	}
	var start, stop int64
	if step > zero {
		start, stop = zero, ln
	} else {
		start, stop = ln-1, -1
	}
	if given[0] {
		start = clamp(idx[0], true)
	}
	if given[one] {
		stop = clamp(idx[one], false)
	}
	// Count the picks first, as CPython's PySlice_AdjustIndices does, so a huge step
	// can't overflow the index.
	var count int64
	switch {
	case step > zero && start < stop:
		count = (stop-start-1)/step + 1
	case step == math.MinInt64 && stop < start:
		count = one
	case step < zero && stop < start:
		count = (start-stop-1)/(-step) + 1
	}
	picks := make([]int, count)
	for k := range picks {
		picks[k] = int(start + int64(k)*step)
	}
	switch x := obj.(type) {
	case List:
		out := make(List, len(picks))
		for i, p := range picks {
			out[i] = x[p]
		}
		return out, nil
	case Tuple:
		out := make(Tuple, len(picks))
		for i, p := range picks {
			out[i] = x[p]
		}
		return out, nil
	}
	rs := []rune(obj.(string))
	var b strings.Builder
	for _, p := range picks {
		b.WriteRune(rs[p])
	}
	return b.String(), nil
}

func (ev *evaluator) call(x *Call) (Value, error) {
	args, err := ev.evalAll(x.Args)
	if err != nil {
		return nil, err
	}
	kw, err := ev.evalKwargs(x.Kwargs)
	if err != nil {
		return nil, err
	}
	var fn Value
	if g, ok := x.Fn.(*Getattr); ok {
		obj, err := ev.eval(g.X)
		if err != nil {
			return nil, err
		}
		if u, ok := obj.(*Undefined); ok {
			return nil, undefErr(u)
		}
		s, isStr := obj.(string)
		if !isStr || !allowedMethods[g.Attr] {
			return nil, typeErr("%s has no method %s(); text methods only work on text", describeValue(obj), g.Attr)
		}
		if err := ev.spend(int64(len(s))); err != nil {
			return nil, err
		}
		return strMethod(s, g.Attr, args, kw)
	}
	fn, err = ev.eval(x.Fn)
	if err != nil {
		return nil, err
	}
	switch f := fn.(type) {
	case *builtin:
		if f.name == "namespace" {
			names := make([]string, len(x.Kwargs))
			for i, k := range x.Kwargs {
				names[i] = k.Name
			}
			return makeNamespace(args, names, kw)
		}
	case *method:
		return strMethod(f.recv, f.name, args, kw)
	case *Undefined:
		return nil, undefErr(f)
	}
	return nil, typeErr("'%s' object is not callable", typeName(fn))
}

func describeValue(v Value) string {
	switch v.(type) {
	case NoneType:
		return "none"
	case *Dict:
		return "a record"
	case List, Tuple:
		return "a list"
	case int64, float64, bool:
		return "a number"
	}
	return "a " + typeName(v)
}

func makeNamespace(args []Value, names []string, kw map[string]Value) (Value, error) {
	d := NewDict()
	for _, a := range args {
		switch x := a.(type) {
		case *Dict:
			for _, k := range x.keys {
				d.Set(k, x.m[k])
			}
		case *Namespace:
			for _, k := range x.attrs.keys {
				d.Set(k, x.attrs.m[k])
			}
		default:
			return nil, typeErr("namespace() takes name=value arguments")
		}
	}
	for _, k := range names {
		d.Set(k, kw[k])
	}
	return &Namespace{attrs: d}, nil
}

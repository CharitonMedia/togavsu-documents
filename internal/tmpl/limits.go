package tmpl

// Limits that keep one template from using unbounded stack, memory or work. Templates
// come from a firm's upload, so a short one must not be able to stop the server or run
// without end. Jinja2 itself gives up far sooner on nesting (Python's recursion limit
// stops it near 100 nested brackets and a few hundred chained operators), and the
// sizes sit far above anything a document needs. These are fixed rules of the engine,
// not settings a firm would change.
const (
	// maxNesting is how deep blocks and expressions may nest.
	maxNesting = five * hundred
	// maxValueSize is the most one value the template makes may hold: bytes of text,
	// or a list's items counted through every list, record and text inside it (4 MiB).
	maxValueSize = one << (twenty + two)
	// maxOutputSize is the most the rendered output may hold, in bytes of text plus
	// pieceCost for each piece (64 MiB).
	maxOutputSize = one << (twenty + six)
	// pieceCost is what each output piece counts toward maxOutputSize besides its text.
	pieceCost = sixtyFour
	// maxWork bounds one render's work: evalCost for every expression evaluated and
	// every loop pass, plus the size of the text and lists it builds or reads through.
	maxWork = one << (twenty + seven)
	// evalCost is what evaluating one expression or running one loop pass counts.
	evalCost = sixteen
)

const nestingMsg = "blocks or expressions are nested too deeply; a template can nest them up to 500 levels"

var errTooLarge = typeErr("this makes text or a list too large for a document; check for something repeated or joined too many times")

func tooLarge() error { return errTooLarge }

func tooMuchWork() error {
	return typeErr("this template does too much work to finish; check for loops inside loops over long lists")
}

func namespaceInside() error {
	return typeErr("a namespace() can't be put inside a list, a record or another namespace; store its values instead")
}

// checkSize reports an error when a value about to be built would be over maxValueSize.
// Callers pass the size before they allocate, so the check comes first.
func checkSize(n int64) error {
	if n < zero || n > maxValueSize {
		return tooLarge()
	}
	return nil
}

// weigh measures a value: bytes of text plus one for every item, through every list,
// tuple, record and namespace inside it, counting shared parts each time they appear,
// as printing or comparing would. It stops with an error once the total passes
// maxValueSize or the value nests deeper than maxNesting, so it never runs long. A
// namespace is allowed only as the value itself: one inside a container could change
// after the container was checked, or hold itself.
func weigh(v Value) (int64, error) {
	w := &weigher{}
	if ns, ok := v.(*Namespace); ok {
		if err := w.dict(ns.attrs, one); err != nil {
			return 0, err
		}
		return w.total, nil
	}
	if err := w.walk(v, one); err != nil {
		return 0, err
	}
	return w.total, nil
}

type weigher struct{ total int64 }

func (w *weigher) add(n int) error {
	w.total += int64(n)
	if w.total > maxValueSize {
		return tooLarge()
	}
	return nil
}

func (w *weigher) walk(v Value, depth int) error {
	if depth > maxNesting {
		return typeErr("a list or record is nested too deeply")
	}
	switch x := v.(type) {
	case string:
		return w.add(len(x) + one)
	case List:
		return w.items(x, depth)
	case Tuple:
		return w.items(x, depth)
	case *Dict:
		return w.dict(x, depth)
	case *Namespace:
		return namespaceInside()
	}
	return w.add(one)
}

func (w *weigher) items(xs []Value, depth int) error {
	if err := w.add(one + len(xs)); err != nil {
		return err
	}
	for _, it := range xs {
		switch it.(type) {
		case List, Tuple, *Dict, *Namespace, string:
			if err := w.walk(it, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *weigher) dict(d *Dict, depth int) error {
	if err := w.add(one + len(d.keys)); err != nil {
		return err
	}
	for _, k := range d.keys {
		if err := w.add(len(k)); err != nil {
			return err
		}
		switch d.m[k].(type) {
		case List, Tuple, *Dict, *Namespace, string:
			if err := w.walk(d.m[k], depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// spend counts work toward maxWork.
func (ev *evaluator) spend(n int64) error {
	ev.work += n
	if ev.work > maxWork || n < zero {
		return tooMuchWork()
	}
	return nil
}

// spendOn counts the work of reading through a value: its text or, for a container,
// its weight. A container from the caller's data may be larger than maxValueSize; it
// counts as that much, since an operation reads at most what the caller gave.
func (ev *evaluator) spendOn(v Value) error {
	switch x := v.(type) {
	case string:
		return ev.spend(int64(len(x)))
	case List, Tuple, *Dict, *Namespace:
		w, err := weigh(v)
		if err == errTooLarge {
			w, err = maxValueSize, nil
		}
		if err != nil {
			return err
		}
		return ev.spend(w)
	}
	return nil
}

// spendCall counts one call of a filter or test made for each item of a list.
func (ev *evaluator) spendCall(v Value, args []Value) error {
	if err := ev.spend(evalCost); err != nil {
		return err
	}
	for _, a := range append([]Value{v}, args...) {
		if err := ev.spendOn(a); err != nil {
			return err
		}
	}
	return nil
}

// spendOnBuilt checks a value the template just built against maxValueSize and counts
// its size as work.
func (ev *evaluator) spendOnBuilt(v Value) error {
	switch x := v.(type) {
	case string:
		if err := checkSize(int64(len(x))); err != nil {
			return err
		}
		return ev.spend(int64(len(x)))
	case List, Tuple, *Dict, *Namespace:
		w, err := weigh(v)
		if err != nil {
			return err
		}
		return ev.spend(w)
	}
	return nil
}

// emit adds a piece to the output, counting it toward maxOutputSize.
func (ev *evaluator) emit(p Piece) error {
	ev.outSize += int64(pieceCost + len(p.Text))
	if ev.outSize > maxOutputSize {
		return ev.t.newError(KindRuntime, p.Pos.Offset, "", "the document this template makes is too large; check for loops that repeat too many times")
	}
	ev.out = append(ev.out, p)
	return nil
}

// exprDepth is how deep an expression's tree goes, stopping once it passes limit so it
// never recurses further than that.
func exprDepth(e Expr, limit int) int {
	if e == nil || limit <= zero {
		return zero
	}
	sub := func(es ...Expr) int {
		m := zero
		for _, c := range es {
			if d := exprDepth(c, limit-1); d > m {
				m = d
			}
			if m >= limit {
				break
			}
		}
		return m + one
	}
	switch x := e.(type) {
	case *ListLit:
		return sub(x.Items...)
	case *TupleLit:
		return sub(x.Items...)
	case *Getattr:
		return sub(x.X)
	case *Getitem:
		return sub(x.X, x.Index)
	case *SliceExpr:
		return sub(x.Start, x.Stop, x.Step)
	case *Unary:
		return sub(x.X)
	case *Binary:
		return sub(x.X, x.Y)
	case *Concat:
		return sub(x.Items...)
	case *Compare:
		es := []Expr{x.X}
		for _, op := range x.Ops {
			es = append(es, op.Y)
		}
		return sub(es...)
	case *CondExpr:
		return sub(x.Cond, x.Then, x.Else)
	case *Filter:
		return sub(append(append([]Expr{x.X}, x.Args...), kwargValues(x.Kwargs)...)...)
	case *Test:
		return sub(append([]Expr{x.X}, x.Args...)...)
	case *Call:
		return sub(append(append([]Expr{x.Fn}, x.Args...), kwargValues(x.Kwargs)...)...)
	}
	return one
}

func kwargValues(kws []Kwarg) []Expr {
	out := make([]Expr, len(kws))
	for i, k := range kws {
		out[i] = k.Value
	}
	return out
}

// tooDeep finds the first block or expression nested deeper than maxNesting, counting
// blocks and the expressions inside them together, as rendering recurses through both.
// It returns the offset where it starts, or -1.
func tooDeep(nodes []Node, depth int) int {
	if depth > maxNesting {
		return -1
	}
	check := func(e Expr) int {
		if e != nil && depth+exprDepth(e, maxNesting-depth+one) > maxNesting {
			return spanOf(e).Start
		}
		return -1
	}
	for _, n := range nodes {
		off := -1
		switch x := n.(type) {
		case *OutputNode:
			off = check(x.X)
		case *SetNode:
			off = check(x.Value)
		case *IfNode:
			if depth+one > maxNesting {
				return x.Start
			}
			for _, br := range x.Branches {
				if off = check(br.Cond); off >= zero {
					break
				}
				if off = tooDeep(br.Body, depth+one); off >= zero {
					break
				}
			}
			if off < zero {
				off = tooDeep(x.Else, depth+one)
			}
		case *ForNode:
			if depth+one > maxNesting {
				return x.Start
			}
			if off = check(x.Iter); off < zero {
				if off = tooDeep(x.Body, depth+one); off < zero {
					off = tooDeep(x.Else, depth+one)
				}
			}
		}
		if off >= zero {
			return off
		}
	}
	return -1
}

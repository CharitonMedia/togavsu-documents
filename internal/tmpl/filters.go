package tmpl

import (
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The filters PRD 12.3 lists. Jinja2's built-ins behave as Jinja2 3.1.2's do;
// default, format_date, ordinal, ternary and title_case behave as DocForge's
// engine/filters.py does; pronoun follows the PRD's rule.

// param is one parameter of a filter's Python signature.
type param struct {
	name string
	def  Value // nil means required
}

type filterFunc func(ev *evaluator, args []Value, extra []Value, kw map[string]Value) (Value, error)

type filterDef struct {
	params  []param // after the value
	varargs bool    // takes *args and **kwargs (format, map, selectattr, rejectattr)
	fn      filterFunc
}

var filters map[string]filterDef

func filterNames() []string {
	out := make([]string, 0, len(filters))
	for k := range filters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var noDefault Value // nil: the parameter is required

func p(name string, def Value) param { return param{name, def} }

func init() {
	none := Value(None)
	filters = map[string]filterDef{
		"default":     {params: []param{p("default_value", ""), p("boolean", false)}, fn: fDefault},
		"length":      {fn: fLength},
		"count":       {fn: fLength},
		"upper":       {fn: strFilter(pyUpper)},
		"lower":       {fn: strFilter(pyLower)},
		"capitalize":  {fn: strFilter(pyCapitalize)},
		"title":       {fn: strFilter(jinjaTitle)},
		"trim":        {params: []param{p("chars", none)}, fn: fTrim},
		"join":        {params: []param{p("d", ""), p("attribute", none)}, fn: fJoin},
		"first":       {fn: fFirst},
		"last":        {fn: fLast},
		"int":         {params: []param{p("default", int64(0)), p("base", int64(ten))}, fn: fInt},
		"float":       {params: []param{p("default", 0.0)}, fn: fFloat},
		"string":      {fn: strFilter(func(s string) string { return s })},
		"list":        {fn: fList},
		"round":       {params: []param{p("precision", int64(0)), p("method", "common")}, fn: fRound},
		"abs":         {fn: fAbs},
		"replace":     {params: []param{p("old", noDefault), p("new", noDefault), p("count", none)}, fn: fReplace},
		"map":         {varargs: true, fn: fMap},
		"selectattr":  {varargs: true, fn: fSelect(false)},
		"rejectattr":  {varargs: true, fn: fSelect(true)},
		"format":      {varargs: true, fn: fFormat},
		"format_date": {params: []param{p("style", "long")}, fn: fFormatDate},
		"ordinal":     {fn: fOrdinal},
		"ternary":     {params: []param{p("true_val", noDefault), p("false_val", "")}, fn: fTernary},
		"title_case":  {fn: fTitleCase},
		"pronoun":     {params: []param{p("ptype", noDefault)}, fn: fPronoun},
	}
}

// bind fills a filter's parameters from positional and keyword arguments, as Python
// does. extra gets positional arguments past the parameters when the filter has
// varargs; keywords not named by a parameter stay in kw.
func bind(name string, def filterDef, args []Value, kw map[string]Value) ([]Value, []Value, map[string]Value, error) {
	out := make([]Value, len(def.params))
	set := make([]bool, len(def.params))
	var extra []Value
	for i, a := range args {
		if i < len(def.params) {
			out[i] = a
			set[i] = true
			continue
		}
		if !def.varargs {
			return nil, nil, nil, typeErr("the %s filter takes at most %d argument(s), %d given", name, len(def.params), len(args))
		}
		extra = append(extra, a)
	}
	rest := map[string]Value{}
	for k, v := range kw {
		found := false
		for i, prm := range def.params {
			if prm.name == k {
				if set[i] {
					return nil, nil, nil, typeErr("the %s filter got two values for %s", name, k)
				}
				out[i] = v
				set[i] = true
				found = true
			}
		}
		if !found {
			if !def.varargs {
				return nil, nil, nil, typeErr("the %s filter has no argument named %s", name, k)
			}
			rest[k] = v
		}
	}
	for i, prm := range def.params {
		if !set[i] {
			if prm.def == nil {
				return nil, nil, nil, typeErr("the %s filter needs the argument %s", name, prm.name)
			}
			out[i] = prm.def
		}
	}
	return out, extra, rest, nil
}

// callFilter runs a filter by name on a value.
func (ev *evaluator) callFilter(name string, v Value, args []Value, kw map[string]Value) (Value, error) {
	def, ok := filters[name]
	if !ok {
		return nil, &pyError{kind: KindRefused, msg: "the filter " + name + " isn't supported", tag: "|" + name}
	}
	bound, extra, rest, err := bind(name, def, args, kw)
	if err != nil {
		return nil, err
	}
	return def.fn(ev, append([]Value{v}, bound...), extra, rest)
}

func strFilter(f func(string) string) filterFunc {
	return func(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
		s, err := toStr(a[0])
		if err != nil {
			return nil, err
		}
		return f(s), nil
	}
}

// fDefault is DocForge's none-aware default.
func fDefault(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	v, def, boolean := a[0], a[one], a[two]
	if _, ok := v.(*Undefined); ok {
		return def, nil
	}
	b, err := truth(boolean)
	if err != nil {
		return nil, err
	}
	if b {
		t, err := truth(v)
		if err != nil {
			return nil, err
		}
		if !t {
			return def, nil
		}
		return v, nil
	}
	if _, ok := v.(NoneType); ok {
		return def, nil
	}
	return v, nil
}

func fLength(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	n, ok, err := pyLen(a[0])
	if err != nil {
		return nil, err
	}
	if ok {
		return int64(n), nil
	}
	items, err := iterate(a[0])
	if err != nil {
		return nil, err
	}
	return int64(len(items)), nil
}

func fTrim(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	s, err := toStr(a[0])
	if err != nil {
		return nil, err
	}
	return pyStrip(s, a[one])
}

func pyStrip(s string, chars Value) (Value, error) {
	switch c := chars.(type) {
	case NoneType:
		return strings.TrimFunc(s, pyIsSpace), nil
	case string:
		return strings.Trim(s, c), nil
	case *Undefined:
		if err := strictUndef(c); err != nil {
			return nil, err
		}
	}
	return nil, typeErr("strip arg must be None or str")
}

func fJoin(ev *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	items, err := iterate(a[0])
	if err != nil {
		return nil, err
	}
	if _, isNone := a[two].(NoneType); !isNone {
		get := attrGetter(a[two], nil)
		for i, it := range items {
			if items[i], err = get(it); err != nil {
				return nil, err
			}
		}
	}
	sep, err := toStr(a[one])
	if err != nil {
		return nil, err
	}
	parts := make([]string, len(items))
	total := int64(zero)
	for i, it := range items {
		if parts[i], err = toStr(it); err != nil {
			return nil, err
		}
		total += int64(len(parts[i]))
		if i > zero {
			total += int64(len(sep))
		}
		if err := checkSize(total); err != nil {
			return nil, err
		}
	}
	return strings.Join(parts, sep), nil
}

func fFirst(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	if g, ok := a[0].(*generator); ok {
		if g.done {
			return &Undefined{Hint: "no first item, the list was empty"}, nil
		}
		v, ok, err := g.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			g.done = true
			return &Undefined{Hint: "no first item, the list was empty"}, nil
		}
		return v, nil
	}
	items, err := iterate(a[0])
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return &Undefined{Hint: "no first item, the list was empty"}, nil
	}
	return items[0], nil
}

func fLast(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	switch a[0].(type) {
	case List, Tuple, string, *Dict:
	case *Undefined:
		if err := strictUndef(a[0]); err != nil {
			return nil, err
		}
	default:
		return nil, typeErr("'%s' object is not reversible", typeName(a[0]))
	}
	items, err := iterate(a[0])
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return &Undefined{Hint: "no last item, the list was empty"}, nil
	}
	return items[len(items)-1], nil
}

// pyIntFromString is Python's int(s, base).
func pyIntFromString(s string, base int64) (int64, bool) {
	s = strings.TrimFunc(s, pyIsSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[one:]
	}
	b := int(base)
	low := strings.ToLower(s)
	if len(low) > one && low[0] == '0' && (base == zero || base == two || base == eight || base == sixteen) {
		switch low[one] {
		case 'b':
			if base == zero || base == two {
				b, s = two, s[two:]
			}
		case 'o':
			if base == zero || base == eight {
				b, s = eight, s[two:]
			}
		case 'x':
			if base == zero || base == sixteen {
				b, s = sixteen, s[two:]
			}
		}
		if b != int(base) && strings.HasPrefix(s, "_") {
			s = s[one:]
		}
	}
	if b == zero {
		b = ten
		if len(s) > one && s[0] == '0' && strings.Trim(s, "0_") != "" {
			return 0, false
		}
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return 0, false
	}
	s = strings.ReplaceAll(s, "_", "")
	var digits strings.Builder
	for _, r := range s {
		if d := unicode.ToLower(r); unicode.IsDigit(r) && r > '\x7f' {
			digits.WriteByte(byte('0' + digitValue(d)))
		} else {
			digits.WriteRune(r)
		}
	}
	n, err := strconv.ParseInt(digits.String(), b, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

func digitValue(r rune) int {
	// Unicode decimal digits come in runs of ten starting at a zero.
	for z := r; z >= r-9; z-- {
		if !unicode.IsDigit(z) {
			return int(r - z - 1)
		}
	}
	return int(r - (r - 9))
}

var pyFloatRe = regexp.MustCompile(`^[+-]?(?:(?:\d(?:_?\d)*)?\.?\d(?:_?\d)*|\d(?:_?\d)*\.)(?:[eE][+-]?\d(?:_?\d)*)?$`)

// pyFloatFromString is Python's float(s).
func pyFloatFromString(s string) (float64, bool) {
	s = strings.TrimFunc(s, pyIsSpace)
	l := strings.ToLower(strings.TrimLeft(s, "+-"))
	sign := 1.0
	if strings.HasPrefix(s, "-") {
		sign = -1
	}
	switch l {
	case "inf", "infinity":
		if strings.Count(s[:len(s)-len(l)], "+")+strings.Count(s[:len(s)-len(l)], "-") <= one {
			return math.Inf(int(sign)), true
		}
	case "nan":
		if len(s)-len(l) <= one {
			return math.NaN(), true
		}
	}
	if !pyFloatRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	if err != nil && !isRangeErr(err) {
		return 0, false
	}
	return f, true
}

// toPyInt is Python's int(v) for the int filter; ok is false on TypeError/ValueError.
func toPyInt(v Value, base int64) (int64, bool, error) {
	switch x := v.(type) {
	case string:
		n, ok := pyIntFromString(x, base)
		return n, ok, nil
	case float64:
		if math.IsNaN(x) {
			return 0, false, nil
		}
		if math.IsInf(x, 0) || math.Abs(x) >= 9.223372036854775807e18 {
			return 0, false, typeErr("cannot convert float %s to integer", pyFloatRepr(x))
		}
		return int64(x), true, nil
	case *Undefined:
		return 0, false, undefErr(x)
	}
	if n, ok := asInt(v); ok {
		return n, true, nil
	}
	return 0, false, nil
}

func toPyFloat(v Value) (float64, bool, error) {
	switch x := v.(type) {
	case string:
		f, ok := pyFloatFromString(x)
		return f, ok, nil
	case *Undefined:
		return 0, false, undefErr(x)
	}
	if f, ok := asNum(v); ok {
		return f, true, nil
	}
	return 0, false, nil
}

func fInt(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	base, ok := asInt(a[two])
	if !ok {
		return nil, typeErr("the int filter's base must be a number")
	}
	if _, isStr := a[0].(string); !isStr && base != ten {
		// int(value) ignores the base for anything but text.
		base = ten
	}
	n, ok, err := toPyInt(a[0], base)
	if err != nil {
		return nil, err
	}
	if ok {
		return n, nil
	}
	f, ok, err := toPyFloat(a[0])
	if err != nil {
		return nil, err
	}
	if !ok {
		return a[one], nil
	}
	n, ok, err = toPyInt(f, ten)
	if err != nil {
		return nil, err
	}
	if !ok {
		return a[one], nil
	}
	return n, nil
}

func fFloat(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	f, ok, err := toPyFloat(a[0])
	if err != nil {
		return nil, err
	}
	if !ok {
		return a[one], nil
	}
	return f, nil
}

func fList(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	items, err := iterate(a[0])
	if err != nil {
		return nil, err
	}
	return append(List{}, items...), nil
}

// pyRoundFloat is Python's round(x, ndigits) for a float.
func pyRoundFloat(x float64, nd int64) float64 {
	if math.IsInf(x, 0) || math.IsNaN(x) || x == zero || nd > twentyTwo {
		return x
	}
	if nd < -308 {
		return math.Copysign(zero, x)
	}
	r := new(big.Rat).SetFloat64(x)
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(ten), big.NewInt(abs64(nd)), nil))
	if nd >= zero {
		r.Mul(r, scale)
	} else {
		r.Quo(r, scale)
	}
	n := roundHalfEven(r)
	out := new(big.Rat).SetInt(n)
	if nd >= zero {
		out.Quo(out, scale)
	} else {
		out.Mul(out, scale)
	}
	f, _ := out.Float64()
	if f == zero {
		return math.Copysign(zero, x)
	}
	return f
}

func abs64(n int64) int64 {
	if n < zero {
		return -n
	}
	return n
}

// roundHalfEven rounds a rational to the nearest integer, ties to even.
func roundHalfEven(r *big.Rat) *big.Int {
	num, den := r.Num(), r.Denom()
	q, m := new(big.Int).DivMod(num, den, new(big.Int)) // floor for den > 0
	twice := new(big.Int).Mul(m, big.NewInt(two))
	switch twice.Cmp(den) {
	case one:
		q.Add(q, big.NewInt(one))
	case zero:
		if q.Bit(zero) == one {
			q.Add(q, big.NewInt(one))
		}
	}
	return q
}

func fRound(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	prec, ok := asInt(a[one])
	if !ok {
		return nil, typeErr("the round filter's precision must be a whole number")
	}
	method, _ := a[two].(string)
	if method != "common" && method != "ceil" && method != "floor" {
		return nil, typeErr("the round filter's method must be common, ceil or floor")
	}
	if err := strictUndef(a[0]); err != nil {
		return nil, err
	}
	if method == "common" {
		if n, ok := asInt(a[0]); ok {
			if prec >= zero {
				return n, nil
			}
			r := new(big.Rat).SetFrac(big.NewInt(n), new(big.Int).Exp(big.NewInt(ten), big.NewInt(-prec), nil))
			q := roundHalfEven(r)
			q.Mul(q, new(big.Int).Exp(big.NewInt(ten), big.NewInt(-prec), nil))
			if !q.IsInt64() {
				return nil, overflow()
			}
			return q.Int64(), nil
		}
		if f, ok := a[0].(float64); ok {
			return pyRoundFloat(f, prec), nil
		}
		return nil, typeErr("type %s doesn't define __round__ method", typeName(a[0]))
	}
	f, ok := asNum(a[0])
	if !ok {
		return nil, unsupported("*", a[0], int64(0))
	}
	scale := math.Pow(ten, float64(prec))
	if method == "ceil" {
		return math.Ceil(f*scale) / scale, nil
	}
	return math.Floor(f*scale) / scale, nil
}

func fAbs(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	if err := strictUndef(a[0]); err != nil {
		return nil, err
	}
	if n, ok := asInt(a[0]); ok {
		if n < zero {
			if n == math.MinInt64 {
				return nil, overflow()
			}
			return -n, nil
		}
		return n, nil
	}
	if f, ok := a[0].(float64); ok {
		return math.Abs(f), nil
	}
	return nil, typeErr("bad operand type for abs(): '%s'", typeName(a[0]))
}

func fReplace(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	s, err := toStr(a[0])
	if err != nil {
		return nil, err
	}
	old, err := toStr(a[one])
	if err != nil {
		return nil, err
	}
	nw, err := toStr(a[two])
	if err != nil {
		return nil, err
	}
	count := int64(-1)
	if _, isNone := a[three].(NoneType); !isNone {
		c, ok := asInt(a[three])
		if !ok {
			return nil, typeErr("the replace filter's count must be a whole number")
		}
		count = c
	}
	return pyReplace(s, old, nw, count)
}

func pyReplace(s, old, nw string, count int64) (Value, error) {
	// Work out the result's size first: an empty old matches between every character,
	// so a short template could otherwise build a huge string.
	n := int64(strings.Count(s, old))
	if count >= zero && count < n {
		n = count
	}
	if err := checkSize(int64(len(s)) + n*(int64(len(nw))-int64(len(old)))); err != nil {
		return nil, err
	}
	if count < zero {
		return strings.ReplaceAll(s, old, nw), nil
	}
	if count > int64(len(s))+1 {
		count = int64(len(s)) + 1
	}
	return strings.Replace(s, old, nw, int(count)), nil
}

// attrGetter is Jinja2's make_attrgetter: a dotted path, with numeric parts as indexes.
func attrGetter(attr Value, def Value) func(Value) (Value, error) {
	var parts []Value
	if s, ok := attr.(string); ok {
		for _, part := range strings.Split(s, ".") {
			if n, err := strconv.ParseInt(part, 10, 64); err == nil && isAllDigits(part) {
				parts = append(parts, n)
			} else {
				parts = append(parts, part)
			}
		}
	} else {
		parts = []Value{attr}
	}
	return func(item Value) (Value, error) {
		for _, part := range parts {
			v, err := getItem(item, part)
			if err != nil {
				return nil, err
			}
			item = v
			if def != nil {
				if _, isU := item.(*Undefined); isU {
					item = def
				}
			}
		}
		return item, nil
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// source reads what a generator filter loops over: lists are read now (Python holds a
// reference), generators lazily.
func source(v Value) (func() (Value, bool, error), error) {
	if g, ok := v.(*generator); ok {
		return func() (Value, bool, error) {
			if g.done {
				return nil, false, nil
			}
			x, ok, err := g.next()
			if !ok || err != nil {
				g.done = true
			}
			return x, ok, err
		}, nil
	}
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	i := zero
	return func() (Value, bool, error) {
		if i >= len(items) {
			return nil, false, nil
		}
		i++
		return items[i-1], true, nil
	}, nil
}

func lazy(src func() (Value, bool, error), f func(Value) (Value, bool, error)) *generator {
	return &generator{next: func() (Value, bool, error) {
		for {
			it, ok, err := src()
			if err != nil || !ok {
				return nil, false, err
			}
			v, keep, err := f(it)
			if err != nil {
				return nil, false, err
			}
			if keep {
				return v, true, nil
			}
		}
	}}
}

func fMap(ev *evaluator, a []Value, extra []Value, kw map[string]Value) (Value, error) {
	src, err := source(a[0])
	if err != nil {
		return nil, err
	}
	if attr, ok := kw["attribute"]; ok && len(extra) == 0 {
		def := kw["default"]
		for k := range kw {
			if k != "attribute" && k != "default" {
				return nil, typeErr("map got an argument it doesn't take: %s", k)
			}
		}
		if _, isNone := def.(NoneType); isNone {
			def = nil
		}
		get := attrGetter(attr, def)
		return lazy(src, func(v Value) (Value, bool, error) {
			r, err := get(v)
			return r, true, err
		}), nil
	}
	if len(extra) == 0 {
		return nil, typeErr("map needs a filter name or attribute=")
	}
	name, ok := extra[0].(string)
	if !ok {
		return nil, typeErr("map's first argument must be a filter name")
	}
	if _, known := filters[name]; !known {
		return nil, &pyError{kind: KindRefused, msg: "the filter " + name + " isn't supported", tag: "|" + name}
	}
	fargs := extra[one:]
	return lazy(src, func(v Value) (Value, bool, error) {
		// Each item runs the filter once, reading the item and the arguments.
		if err := ev.spendCall(v, fargs); err != nil {
			return nil, false, err
		}
		r, err := ev.callFilter(name, v, fargs, kw)
		if err == nil {
			err = ev.spendOnBuilt(r)
		}
		return r, true, err
	}), nil
}

func fSelect(reject bool) filterFunc {
	return func(ev *evaluator, a []Value, extra []Value, kw map[string]Value) (Value, error) {
		src, err := source(a[0])
		if err != nil {
			return nil, err
		}
		if len(extra) == 0 {
			return nil, typeErr("selectattr and rejectattr need an attribute name")
		}
		get := attrGetter(extra[0], nil)
		var test func(Value) (bool, error)
		if len(extra) >= two {
			name, ok := extra[one].(string)
			if !ok {
				return nil, typeErr("the test name must be text")
			}
			tf, known := selectTests[name]
			if !known {
				return nil, &pyError{kind: KindRefused, msg: "the test " + name + " isn't supported in selectattr and rejectattr", tag: name}
			}
			targs := extra[two:]
			if len(kw) > 0 {
				return nil, typeErr("tests don't take keyword arguments")
			}
			test = func(v Value) (bool, error) {
				// Each item runs the test once, reading the item and the arguments.
				if err := ev.spendCall(v, targs); err != nil {
					return false, err
				}
				return tf(v, targs)
			}
		} else {
			test = truth
		}
		return lazy(src, func(v Value) (Value, bool, error) {
			x, err := get(v)
			if err != nil {
				return nil, false, err
			}
			ok, err := test(x)
			if err != nil {
				return nil, false, err
			}
			return v, ok != reject, nil
		}), nil
	}
}

func fFormat(_ *evaluator, a []Value, extra []Value, kw map[string]Value) (Value, error) {
	s, err := toStr(a[0])
	if err != nil {
		return nil, err
	}
	if len(extra) > 0 && len(kw) > 0 {
		return nil, typeErr("the format filter can't take both positional and keyword arguments")
	}
	if len(kw) > 0 {
		d := NewDict()
		keys := make([]string, 0, len(kw))
		for k := range kw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d.Set(k, kw[k])
		}
		return pyPercent(s, d)
	}
	return pyPercent(s, Tuple(extra))
}

var months = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// strptimeYMD is Python's strptime(value, "%Y-%m-%d").
func strptimeYMD(s string) (y, m, d int, ok bool) {
	i := zero
	num := func(min, max int) (int, bool) {
		j := i
		for j < len(s) && j-i < max && isDigit(s[j]) {
			j++
		}
		if j-i < min {
			return 0, false
		}
		n, _ := strconv.Atoi(s[i:j])
		i = j
		return n, true
	}
	if y, ok = num(four, four); !ok {
		return
	}
	if i >= len(s) || s[i] != '-' {
		return 0, 0, 0, false
	}
	i++
	// %m: 1[0-2]|0[1-9]|[1-9]
	if m, ok = monthOrDay(s, &i, twelve); !ok {
		return
	}
	if i >= len(s) || s[i] != '-' {
		return 0, 0, 0, false
	}
	i++
	// %d: 3[01]|[12]\d|0[1-9]|[1-9]| [1-9]
	if i < len(s) && s[i] == ' ' && i+1 < len(s) && s[i+1] >= '1' && s[i+1] <= '9' {
		d = int(s[i+1] - '0')
		i += two
	} else if d, ok = monthOrDay(s, &i, thirtyOne); !ok {
		return
	}
	if i != len(s) {
		return 0, 0, 0, false
	}
	_ = num
	// The date must exist.
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d || y < one {
		return 0, 0, 0, false
	}
	return y, m, d, true
}

// monthOrDay reads a two-digit-or-one-digit field no larger than max, preferring two
// digits as the regex alternation does.
func monthOrDay(s string, i *int, max int) (int, bool) {
	j := *i
	if j+1 < len(s) && isDigit(s[j]) && isDigit(s[j+1]) {
		n := int(s[j]-'0')*10 + int(s[j+1]-'0')
		if n >= one && n <= max && !(s[j] == '0' && s[j+1] == '0') {
			*i = j + 2
			return n, true
		}
	}
	if j < len(s) && s[j] >= '1' && s[j] <= '9' {
		*i = j + 1
		return int(s[j] - '0'), true
	}
	return 0, false
}

func fFormatDate(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	t, err := truth(a[0])
	if err != nil {
		return nil, err
	}
	if !t {
		return "", nil
	}
	s, err := toStr(a[0])
	if err != nil {
		return nil, err
	}
	y, m, d, ok := strptimeYMD(s)
	if !ok {
		return s, nil
	}
	style, err := toStrEq(a[one])
	if err != nil {
		return nil, err
	}
	ys := strconv.Itoa(y)
	switch style {
	case "short":
		return pad2(m) + "/" + pad2(d) + "/" + ys, nil
	case "year":
		return ys, nil
	}
	return strings.ReplaceAll(months[m-1]+" "+pad2(d)+", "+ys, " 0", " "), nil
}

// toStrEq reads a string argument for an == comparison (non-strings never match).
func toStrEq(v Value) (string, error) {
	if err := strictUndef(v); err != nil {
		return "", err
	}
	s, _ := v.(string)
	return s, nil
}

func pad2(n int) string {
	if n < ten {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

var ordinalWords = [...]string{"", "First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh", "Eighth", "Ninth", "Tenth",
	"Eleventh", "Twelfth", "Thirteenth", "Fourteenth", "Fifteenth", "Sixteenth", "Seventeenth", "Eighteenth", "Nineteenth", "Twentieth"}

func fOrdinal(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	n, ok, err := toPyInt(a[0], ten)
	if err != nil {
		return nil, err
	}
	if !ok {
		s, _ := repr(a[0])
		if _, isStr := a[0].(string); isStr {
			return nil, typeErr("invalid literal for int() with base 10: %s", s)
		}
		return nil, typeErr("int() argument must be a string or a number, not '%s'", typeName(a[0]))
	}
	if n >= one && n <= twenty {
		return ordinalWords[n], nil
	}
	_, m10 := intDivmod(n, ten)
	_, m100 := intDivmod(n, hundred)
	suffix := "th"
	switch {
	case m10 == one && m100 != eleven:
		suffix = "st"
	case m10 == two && m100 != twelve:
		suffix = "nd"
	case m10 == three && m100 != thirteen:
		suffix = "rd"
	}
	return itoa(n) + suffix, nil
}

func fTitleCase(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	t, err := truth(a[0])
	if err != nil {
		return nil, err
	}
	if !t {
		return "", nil
	}
	s, err := toStr(a[0])
	if err != nil {
		return nil, err
	}
	return pyTitle(s), nil
}

func fTernary(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	t, err := truth(a[0])
	if err != nil {
		return nil, err
	}
	if t {
		return a[one], nil
	}
	return a[two], nil
}

var pronouns = map[string][3]string{
	// subject, object, possessive, reflexive by gender
	"subject":    {"he", "she", "they"},
	"subjective": {"he", "she", "they"},
	"object":     {"him", "her", "them"},
	"objective":  {"him", "her", "them"},
	"possessive": {"his", "her", "their"},
	"reflexive":  {"himself", "herself", "themselves"},
}

// fPronoun matches DocForge for "Male" and "Female" and gives they, them, their or
// themselves for any other non-empty value (PRD 12.3).
func fPronoun(_ *evaluator, a []Value, _ []Value, _ map[string]Value) (Value, error) {
	person, ptype := a[0], a[one]
	t, err := truth(person)
	if err != nil {
		return nil, err
	}
	if !t {
		return "", nil
	}
	gender := ""
	switch x := person.(type) {
	case *Dict:
		if g, ok := x.Get("gender"); ok {
			if s, ok := g.(string); ok {
				gender = s
			}
		}
	case *Namespace:
		if g, ok := x.attrs.Get("gender"); ok {
			if s, ok := g.(string); ok {
				gender = s
			}
		}
	case string:
		switch strings.ToLower(strings.TrimFunc(x, pyIsSpace)) {
		case "male", "he", "him", "his", "himself":
			gender = "Male"
		case "female", "she", "her", "hers", "herself":
			gender = "Female"
		}
	}
	which := two
	switch gender {
	case "Male":
		which = zero
	case "Female":
		which = one
	}
	pt, err := toStrEq(ptype)
	if err != nil {
		return nil, err
	}
	forms, ok := pronouns[pt]
	if !ok {
		return "", nil
	}
	return forms[which], nil
}

// Python string helpers.

func pyUpper(s string) string {
	var b strings.Builder
	for _, r := range s {
		if m, ok := upperSpecial[r]; ok {
			b.WriteString(m)
		} else {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

func pyLower(s string) string { return lowerRunes([]rune(s), zero) }

// lowerRunes is Python's str.lower() of rs[from:], with the characters before from
// still counting for a final sigma, as in Python's capitalize().
func lowerRunes(rs []rune, from int) string {
	var b strings.Builder
	for i := from; i < len(rs); i++ {
		b.WriteString(lowerAt(rs, i))
	}
	return b.String()
}

// capitalSigma and its two lower-case forms.
const (
	capitalSigma = '\u03a3'
	finalSigma   = '\u03c2'
	smallSigma   = '\u03c3'
)

// lowerAt is Python's lower-casing of rs[i] in its place: full mappings, and a capital
// sigma that ends a word becomes the final form, as CPython's handle_capital_sigma.
func lowerAt(rs []rune, i int) string {
	r := rs[i]
	if m, ok := lowerSpecial[r]; ok {
		return m
	}
	if r != capitalSigma {
		return string(unicode.ToLower(r))
	}
	j := i - 1
	for j >= zero && caseIgnorable(rs[j]) {
		j--
	}
	final := j >= zero && isCased(rs[j])
	if final {
		j = i + 1
		for j < len(rs) && caseIgnorable(rs[j]) {
			j++
		}
		final = j == len(rs) || !isCased(rs[j])
	}
	if final {
		return string(finalSigma)
	}
	return string(smallSigma)
}

func isCased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

// caseIgnorable is Unicode's Case_Ignorable: marks, format characters, modifiers, and
// the apostrophes, periods and colons that sit inside words.
func caseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '\u00b7', '\u0387', '\u055f', '\u05f4', '\u2018', '\u2019', '\u2024',
		'\u2027', '\ufe13', '\ufe52', '\ufe55', '\uff07', '\uff0e', '\uff1a':
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// pyTitle is Python's str.title(): a letter after a cased letter is lower-cased,
// any other letter is title-cased.
func pyTitle(s string) string {
	var b strings.Builder
	rs := []rune(s)
	prevCased := false
	for i, r := range rs {
		if prevCased {
			b.WriteString(lowerAt(rs, i))
		} else {
			b.WriteString(titleRune(r))
		}
		prevCased = isCased(r)
	}
	return b.String()
}

func titleRune(r rune) string {
	if m, ok := titleSpecial[r]; ok {
		return m
	}
	return string(unicode.ToTitle(r))
}

// pyCapitalize is Python's str.capitalize(): the first character title-cased, the rest
// lower-cased.
func pyCapitalize(s string) string {
	if s == "" {
		return s
	}
	rs := []rune(s)
	return titleRune(rs[0]) + lowerRunes(rs, one)
}

// jinjaTitle is Jinja2's title filter: each piece after a run of spaces, hyphens or
// opening brackets starts upper-case and the rest is lower-cased.
func jinjaTitle(s string) string {
	var b strings.Builder
	last := zero
	emit := func(item string) {
		if item == "" {
			return
		}
		r, n := utf8.DecodeRuneInString(item)
		b.WriteString(pyUpper(string(r)))
		b.WriteString(pyLower(item[n:]))
	}
	for _, loc := range wordBeginningIndex(s) {
		emit(s[last:loc[0]])
		emit(s[loc[0]:loc[one]])
		last = loc[one]
	}
	emit(s[last:])
	return b.String()
}

// wordBeginningIndex finds runs of [-\s({\[<] with Python's idea of \s.
func wordBeginningIndex(s string) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range s {
		sep := r == '-' || r == '(' || r == '{' || r == '[' || r == '<' || pyIsSpace(r)
		switch {
		case sep && start < zero:
			start = i
		case !sep && start >= zero:
			out = append(out, [2]int{start, i})
			start = -1
		}
	}
	if start >= zero {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}

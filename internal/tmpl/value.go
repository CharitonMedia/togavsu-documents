package tmpl

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Value is a template value. The engine works with these Go types, which stand for
// Python's: NoneType (None), bool, int64 (int), float64 (float), string (str), List
// (list), Tuple (tuple), *Dict (dict), *Namespace, *Undefined, and a few internal ones
// (generators from map, selectattr and rejectattr; the loop object; bound methods).
type Value = any

// NoneType is Python's None.
type NoneType struct{}

// None is the none value.
var None = NoneType{}

// List is a Python list.
type List []Value

// Tuple is a Python tuple.
type Tuple []Value

// Dict is a Python dict with string keys, in insertion order.
type Dict struct {
	keys []string
	m    map[string]Value
}

// NewDict makes an empty dict.
func NewDict() *Dict { return &Dict{m: map[string]Value{}} }

// Set adds or replaces a key, keeping the first insertion's place.
func (d *Dict) Set(k string, v Value) {
	if _, ok := d.m[k]; !ok {
		d.keys = append(d.keys, k)
	}
	d.m[k] = v
}

// Get reads a key.
func (d *Dict) Get(k string) (Value, bool) {
	v, ok := d.m[k]
	return v, ok
}

// Keys lists the keys in order.
func (d *Dict) Keys() []string { return d.keys }

// Len is the number of keys.
func (d *Dict) Len() int { return len(d.keys) }

// Namespace is the object namespace() makes; {% set ns.attr = x %} writes to it.
type Namespace struct{ attrs *Dict }

// Undefined is a name or attribute nothing defines. Strict ones (every undefined but the
// one an inline if without else gives) stop rendering when used.
type Undefined struct {
	Name    string // name or dotted path, when known
	Hint    string // why it is undefined, when it isn't simply a missing name
	Lenient bool   // Jinja2's plain Undefined, from "a if cond" with no else
}

// generator is the lazy result of map, selectattr and rejectattr: it can be read once.
type generator struct {
	next func() (Value, bool, error)
	done bool
}

// loopVal is the loop variable inside a for block.
type loopVal struct {
	index0, length int
}

// method is a string method read without calling it.
type method struct {
	recv string
	name string
}

// builtin is a global function (namespace).
type builtin struct{ name string }

// pyError is a Python-style error raised while evaluating; the evaluator adds the place.
type pyError struct {
	kind ErrorKind
	msg  string
	name string // undefined name
	tag  string
}

func (e *pyError) Error() string { return e.msg }

func typeErr(format string, a ...any) error {
	return &pyError{kind: KindRuntime, msg: fmt.Sprintf(format, a...)}
}

func undefErr(u *Undefined) error {
	name := u.Name
	msg := ""
	switch {
	case name != "" && u.Hint != "":
		msg = name + " isn't defined (" + u.Hint + ")"
	case name != "":
		msg = name + " isn't defined"
	case u.Hint != "":
		msg = u.Hint
	default:
		msg = "a value used here isn't defined"
	}
	return &pyError{kind: KindUndefined, msg: msg, name: name}
}

// FromGo converts Go data (as JSON decoding or a caller builds it) to template values.
// Maps with string keys become dicts with sorted keys; slices become lists; json.Number
// becomes an int or a float. Use *Dict directly to keep a key order.
func FromGo(v any) Value {
	switch x := v.(type) {
	case nil:
		return None
	case NoneType, bool, int64, float64, string, *Dict, *Namespace, *Undefined, List, Tuple:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint8:
		return int64(x)
	case uint32:
		return int64(x)
	case float32:
		return float64(x)
	case json.Number:
		if i, err := x.Int64(); err == nil && !strings.ContainsAny(string(x), ".eE") {
			return i
		}
		f, _ := x.Float64()
		return f
	case []any:
		out := make(List, len(x))
		for i, e := range x {
			out[i] = FromGo(e)
		}
		return out
	case []string:
		out := make(List, len(x))
		for i, e := range x {
			out[i] = e
		}
		return out
	case map[string]any:
		d := NewDict()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d.Set(k, FromGo(x[k]))
		}
		return d
	case map[string]string:
		d := NewDict()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d.Set(k, x[k])
		}
		return d
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make(List, rv.Len())
		for i := range out {
			out[i] = FromGo(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			d := NewDict()
			keys := rv.MapKeys()
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
			for _, k := range keys {
				d.Set(k.String(), FromGo(rv.MapIndex(k).Interface()))
			}
			return d
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint16, reflect.Uint64:
		return int64(rv.Uint())
	case reflect.Pointer:
		if rv.IsNil() {
			return None
		}
		return FromGo(rv.Elem().Interface())
	}
	return fmt.Sprint(v)
}

// typeName is Python's type name, for messages.
func typeName(v Value) string {
	switch v.(type) {
	case NoneType:
		return "NoneType"
	case bool:
		return "bool"
	case int64:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case List:
		return "list"
	case Tuple:
		return "tuple"
	case *Dict:
		return "dict"
	case *Namespace:
		return "Namespace"
	case *Undefined:
		return "Undefined"
	case *generator:
		return "generator"
	case *loopVal:
		return "LoopContext"
	case *method, *builtin:
		return "builtin_function_or_method"
	}
	return "object"
}

// toStr is Python's str() as Jinja2 prints values.
func toStr(v Value) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case *Undefined:
		if x.Lenient {
			return "", nil
		}
		return "", undefErr(x)
	case *generator:
		return "", typeErr("a list made by map, selectattr or rejectattr can't be printed directly; add |join or |list")
	case *method, *builtin:
		return "", typeErr("a method can't be printed; call it with ()")
	}
	return repr(v)
}

// repr is Python's repr().
func repr(v Value) (string, error) {
	switch x := v.(type) {
	case NoneType:
		return "None", nil
	case bool:
		if x {
			return "True", nil
		}
		return "False", nil
	case int64:
		return strconv.FormatInt(x, ten), nil
	case float64:
		return pyFloatRepr(x), nil
	case string:
		return pyStrRepr(x), nil
	case List:
		s, err := reprItems([]Value(x))
		return "[" + s + "]", err
	case Tuple:
		s, err := reprItems([]Value(x))
		if len(x) == one {
			s += ","
		}
		return "(" + s + ")", err
	case *Dict:
		return reprDict(x)
	case *Namespace:
		s, err := reprDict(x.attrs)
		return "<Namespace " + s + ">", err
	case *Undefined:
		return "Undefined", nil
	case *loopVal:
		return fmt.Sprintf("<LoopContext %d/%d>", x.index0+1, x.length), nil
	}
	return toStr(v)
}

func reprItems(items []Value) (string, error) {
	parts := make([]string, len(items))
	for i, it := range items {
		s, err := repr(it)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return strings.Join(parts, ", "), nil
}

func reprDict(d *Dict) (string, error) {
	parts := make([]string, 0, d.Len())
	for _, k := range d.keys {
		s, err := repr(d.m[k])
		if err != nil {
			return "", err
		}
		parts = append(parts, pyStrRepr(k)+": "+s)
	}
	return "{" + strings.Join(parts, ", ") + "}", nil
}

// pyStrRepr quotes a string the way Python's repr does.
func pyStrRepr(s string) string {
	q := byte('\'')
	if strings.IndexByte(s, '\'') >= zero && strings.IndexByte(s, '"') < zero {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for _, r := range s {
		switch {
		case r == rune(q) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < ' ' || r == '\x7f':
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < '\x7f':
			b.WriteRune(r)
		case !pyPrintable(r):
			switch {
			case r <= '\u00ff':
				fmt.Fprintf(&b, `\x%02x`, r)
			case r <= '\uffff':
				fmt.Fprintf(&b, `\u%04x`, r)
			default:
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(q)
	return b.String()
}

func pyPrintable(r rune) bool {
	if r == utf8.RuneError {
		return false
	}
	if unicode.Is(unicode.Zs, r) {
		return r == ' '
	}
	return unicode.IsPrint(r)
}

// pyFloatRepr is Python's repr() of a float: the shortest digits that read back the
// same, in fixed notation for exponents -4 to 15 and scientific notation otherwise.
func pyFloatRepr(f float64) string {
	switch {
	case math.IsInf(f, one):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	case f == zero:
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	e := strconv.FormatFloat(f, 'e', -1, sixtyFour) // -d.dddde±XX
	neg := false
	if e[0] == '-' {
		neg = true
		e = e[one:]
	}
	mant, expS, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expS)
	dig := strings.Replace(mant, ".", "", one)
	var out string
	if exp < -4 || exp >= sixteen {
		out = dig[:one]
		if len(dig) > one {
			out += "." + dig[one:]
		}
		sign := "+"
		if exp < zero {
			sign = "-"
			exp = -exp
		}
		es := strconv.Itoa(exp)
		if len(es) < two {
			es = "0" + es
		}
		out += "e" + sign + es
	} else if exp < zero {
		out = "0." + strings.Repeat("0", -exp-1) + dig
	} else {
		if len(dig) <= exp+1 {
			out = dig + strings.Repeat("0", exp+1-len(dig)) + ".0"
		} else {
			out = dig[:exp+1] + "." + dig[exp+1:]
		}
	}
	if neg {
		out = "-" + out
	}
	return out
}

// truth is Python's bool().
func truth(v Value) (bool, error) {
	switch x := v.(type) {
	case NoneType:
		return false, nil
	case bool:
		return x, nil
	case int64:
		return x != zero, nil
	case float64:
		return x != zero, nil
	case string:
		return x != "", nil
	case List:
		return len(x) > 0, nil
	case Tuple:
		return len(x) > 0, nil
	case *Dict:
		return x.Len() > zero, nil
	case *Undefined:
		if x.Lenient {
			return false, nil
		}
		return false, undefErr(x)
	}
	return true, nil
}

// numeric values: bool counts as int, as in Python.
func asInt(v Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case bool:
		if x {
			return one, true
		}
		return 0, true
	}
	return 0, false
}

func asNum(v Value) (float64, bool) {
	if i, ok := asInt(v); ok {
		return float64(i), true
	}
	if f, ok := v.(float64); ok {
		return f, true
	}
	return 0, false
}

func isNumber(v Value) bool {
	switch v.(type) {
	case int64, bool, float64:
		return true
	}
	return false
}

// strictUndef returns the error for a strict undefined, or nil.
func strictUndef(vs ...Value) error {
	for _, v := range vs {
		if u, ok := v.(*Undefined); ok && !u.Lenient {
			return undefErr(u)
		}
	}
	return nil
}

// pyEq is Python's ==.
func pyEq(a, b Value) (bool, error) {
	if err := strictUndef(a, b); err != nil {
		return false, err
	}
	if isNumber(a) && isNumber(b) {
		ai, aok := asInt(a)
		bi, bok := asInt(b)
		if aok && bok {
			return ai == bi, nil
		}
		return numCmp(a, b) == zero, nil
	}
	switch x := a.(type) {
	case NoneType:
		_, ok := b.(NoneType)
		return ok, nil
	case string:
		y, ok := b.(string)
		return ok && x == y, nil
	case List:
		y, ok := b.(List)
		if !ok {
			return false, nil
		}
		return seqEq(x, y)
	case Tuple:
		y, ok := b.(Tuple)
		if !ok {
			return false, nil
		}
		return seqEq(x, y)
	case *Dict:
		y, ok := b.(*Dict)
		if !ok || x.Len() != y.Len() {
			return false, nil
		}
		for _, k := range x.keys {
			yv, ok := y.m[k]
			if !ok {
				return false, nil
			}
			eq, err := pyEq(x.m[k], yv)
			if err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	case *Undefined:
		_, ok := b.(*Undefined)
		return ok, nil
	}
	return a == b, nil
}

func seqEq(x, y []Value) (bool, error) {
	if len(x) != len(y) {
		return false, nil
	}
	for i := range x {
		eq, err := pyEq(x[i], y[i])
		if err != nil || !eq {
			return false, err
		}
	}
	return true, nil
}

// numCmp compares two numbers exactly, as Python compares int and float.
func numCmp(a, b Value) int {
	ai, aok := asInt(a)
	bi, bok := asInt(b)
	if aok && bok {
		switch {
		case ai < bi:
			return -1
		case ai > bi:
			return one
		}
		return zero
	}
	af, _ := asNum(a)
	bf, _ := asNum(b)
	if math.IsNaN(af) || math.IsNaN(bf) {
		return two // unordered
	}
	if aok || bok {
		// Exact comparison of an int with a float.
		var ra, rb big.Rat
		if aok {
			ra.SetInt64(ai)
		} else if math.IsInf(af, 0) {
			return infCmp(af)
		} else {
			ra.SetFloat64(af)
		}
		if bok {
			rb.SetInt64(bi)
		} else if math.IsInf(bf, 0) {
			return -infCmp(bf)
		} else {
			rb.SetFloat64(bf)
		}
		return ra.Cmp(&rb)
	}
	switch {
	case af < bf:
		return -1
	case af > bf:
		return one
	}
	return zero
}

func infCmp(f float64) int {
	if f > zero {
		return one
	}
	return -1
}

// pyCompare is Python's ordering comparisons.
func pyCompare(op string, a, b Value) (bool, error) {
	if err := strictUndef(a, b); err != nil {
		return false, err
	}
	c, err := pyOrder(op, a, b)
	if err != nil {
		return false, err
	}
	if c == two {
		return false, nil
	}
	switch op {
	case "<":
		return c < zero, nil
	case ">":
		return c > zero, nil
	case "<=":
		return c <= zero, nil
	case ">=":
		return c >= zero, nil
	}
	return false, nil
}

func pyOrder(op string, a, b Value) (int, error) {
	if isNumber(a) && isNumber(b) {
		return numCmp(a, b), nil
	}
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return strings.Compare(x, y), nil
		}
	case List:
		if y, ok := b.(List); ok {
			return seqOrder(op, x, y)
		}
	case Tuple:
		if y, ok := b.(Tuple); ok {
			return seqOrder(op, x, y)
		}
	}
	return 0, typeErr("'%s' not supported between instances of '%s' and '%s'", op, typeName(a), typeName(b))
}

func seqOrder(op string, x, y []Value) (int, error) {
	for i := 0; i < len(x) && i < len(y); i++ {
		eq, err := pyEq(x[i], y[i])
		if err != nil {
			return 0, err
		}
		if !eq {
			return pyOrder(op, x[i], y[i])
		}
	}
	switch {
	case len(x) < len(y):
		return -1, nil
	case len(x) > len(y):
		return one, nil
	}
	return 0, nil
}

// pyContains is Python's "item in container".
func pyContains(item, c Value) (bool, error) {
	if err := strictUndef(c); err != nil {
		return false, err
	}
	switch x := c.(type) {
	case string:
		if err := strictUndef(item); err != nil {
			return false, err
		}
		s, ok := item.(string)
		if !ok {
			return false, typeErr("'in <string>' requires string as left operand, not %s", typeName(item))
		}
		return strings.Contains(x, s), nil
	case *Dict:
		if err := strictUndef(item); err != nil {
			return false, err
		}
		s, ok := item.(string)
		if !ok {
			return false, nil
		}
		_, has := x.m[s]
		return has, nil
	case List, Tuple, *generator:
		items, err := iterate(c)
		if err != nil {
			return false, err
		}
		for _, it := range items {
			eq, err := pyEq(item, it)
			if err != nil {
				return false, err
			}
			if eq {
				return true, nil
			}
		}
		return false, nil
	}
	return false, typeErr("argument of type '%s' is not iterable", typeName(c))
}

// iterate is Python's iter() drained into a slice. The slice is always new, so a
// caller may change it without changing the value it came from.
func iterate(v Value) ([]Value, error) {
	switch x := v.(type) {
	case List:
		return append([]Value(nil), x...), nil
	case Tuple:
		return append([]Value(nil), x...), nil
	case string:
		out := make([]Value, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	case *Dict:
		out := make([]Value, len(x.keys))
		for i, k := range x.keys {
			out[i] = k
		}
		return out, nil
	case *generator:
		var out []Value
		for !x.done {
			v, ok, err := x.next()
			if err != nil {
				return nil, err
			}
			if !ok {
				x.done = true
				break
			}
			out = append(out, v)
		}
		return out, nil
	case *Undefined:
		if x.Lenient {
			return nil, nil
		}
		return nil, undefErr(x)
	}
	return nil, typeErr("'%s' object is not iterable", typeName(v))
}

// pyLen is Python's len().
func pyLen(v Value) (int, bool, error) {
	switch x := v.(type) {
	case string:
		return utf8.RuneCountInString(x), true, nil
	case List:
		return len(x), true, nil
	case Tuple:
		return len(x), true, nil
	case *Dict:
		return x.Len(), true, nil
	case *Undefined:
		if x.Lenient {
			return 0, true, nil
		}
		return 0, false, undefErr(x)
	}
	return 0, false, nil
}

func itoa(i int64) string { return strconv.FormatInt(i, ten) }

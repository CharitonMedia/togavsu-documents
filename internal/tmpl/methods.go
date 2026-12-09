package tmpl

import (
	"strings"
	"unicode/utf8"
)

// The string methods PRD 12.3 lists, with Python's behavior.

func methodArgs(name string, params []param, args []Value, kw map[string]Value) ([]Value, error) {
	out, _, _, err := bind("."+name+"()", filterDef{params: params}, args, kw)
	if err != nil {
		return nil, err
	}
	for _, v := range out {
		if err := strictUndef(v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func strMethod(s, name string, args []Value, kw map[string]Value) (Value, error) {
	none := Value(None)
	switch name {
	case "upper", "lower", "title", "capitalize":
		if _, err := methodArgs(name, nil, args, kw); err != nil {
			return nil, err
		}
		switch name {
		case "upper":
			return pyUpper(s), nil
		case "lower":
			return pyLower(s), nil
		case "title":
			return pyTitle(s), nil
		}
		return pyCapitalize(s), nil
	case "strip":
		a, err := methodArgs(name, []param{p("chars", none)}, args, kw)
		if err != nil {
			return nil, err
		}
		return pyStrip(s, a[0])
	case "split":
		a, err := methodArgs(name, []param{p("sep", none), p("maxsplit", int64(-1))}, args, kw)
		if err != nil {
			return nil, err
		}
		max, ok := asInt(a[one])
		if !ok {
			return nil, typeErr("maxsplit must be a whole number")
		}
		switch sep := a[0].(type) {
		case NoneType:
			return pySplitSpace(s, max), nil
		case string:
			if sep == "" {
				return nil, typeErr("empty separator")
			}
			n := -1
			if max >= zero {
				n = int(max) + 1
			}
			parts := strings.SplitN(s, sep, n)
			out := make(List, len(parts))
			for i, x := range parts {
				out[i] = x
			}
			return out, nil
		}
		return nil, typeErr("must be str or None, not %s", typeName(a[0]))
	case "replace":
		a, err := methodArgs(name, []param{p("old", noDefault), p("new", noDefault), p("count", int64(-1))}, args, kw)
		if err != nil {
			return nil, err
		}
		old, ok1 := a[0].(string)
		nw, ok2 := a[one].(string)
		c, ok3 := asInt(a[two])
		if !ok1 || !ok2 || !ok3 {
			return nil, typeErr(".replace() takes two pieces of text and an optional count")
		}
		return pyReplace(s, old, nw, c), nil
	case "startswith", "endswith":
		if len(kw) > 0 {
			return nil, typeErr(".%s() takes no keyword arguments", name)
		}
		a, err := methodArgs(name, []param{p("prefix", noDefault), p("start", none), p("end", none)}, args, nil)
		if err != nil {
			return nil, err
		}
		rs := []rune(s)
		lo, hi, err := sliceBounds(len(rs), a[one], a[two])
		if err != nil {
			return nil, err
		}
		if lo > hi {
			return false, nil
		}
		sub := string(rs[lo:hi])
		var cands []Value
		switch x := a[0].(type) {
		case string:
			cands = []Value{x}
		case Tuple:
			cands = x
		default:
			return nil, typeErr("%s first arg must be str or a tuple of str, not %s", name, typeName(a[0]))
		}
		for _, c := range cands {
			cs, ok := c.(string)
			if !ok {
				return nil, typeErr("tuple for %s must only contain str, not %s", name, typeName(c))
			}
			if name == "startswith" && strings.HasPrefix(sub, cs) || name == "endswith" && strings.HasSuffix(sub, cs) {
				return true, nil
			}
		}
		return false, nil
	}
	return nil, typeErr("the method .%s() isn't supported", name)
}

// sliceBounds resolves Python start and end arguments against a length.
func sliceBounds(n int, start, end Value) (int, int, error) {
	get := func(v Value, def int) (int, error) {
		if _, isNone := v.(NoneType); isNone {
			return def, nil
		}
		i, ok := asInt(v)
		if !ok {
			return 0, typeErr("slice indices must be whole numbers or none")
		}
		if i < zero {
			i += int64(n)
			if i < zero {
				i = zero
			}
		}
		if i > int64(n) {
			i = int64(n)
		}
		return int(i), nil
	}
	lo, err := get(start, zero)
	if err != nil {
		return 0, 0, err
	}
	hi, err := get(end, n)
	return lo, hi, err
}

// pySplitSpace is Python's str.split() with no separator.
func pySplitSpace(s string, max int64) List {
	out := List{}
	i := zero
	for {
		for i < len(s) {
			r, n := utf8.DecodeRuneInString(s[i:])
			if !pyIsSpace(r) {
				break
			}
			i += n
		}
		if i >= len(s) {
			return out
		}
		if max >= zero && int64(len(out)) == max {
			out = append(out, s[i:])
			return out
		}
		j := i
		for j < len(s) {
			r, n := utf8.DecodeRuneInString(s[j:])
			if pyIsSpace(r) {
				break
			}
			j += n
		}
		out = append(out, s[i:j])
		i = j
	}
}

package tmpl

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// pyPercent is Python's printf-style string formatting, format % args, which the
// format filter and the % operator on text both use.
func pyPercent(format string, args Value) (Value, error) {
	var list []Value
	var dict *Dict
	single := false
	switch x := args.(type) {
	case Tuple:
		list = x
	case *Dict:
		dict = x
		single = true
		list = []Value{x}
	default:
		single = true
		list = []Value{args}
	}
	idx := zero
	nextArg := func() (Value, error) {
		if idx >= len(list) {
			return nil, typeErr("not enough arguments for format string")
		}
		v := list[idx]
		idx++
		return v, nil
	}
	var b strings.Builder
	usedKey := false
	for i := 0; i < len(format); {
		c := format[i]
		if c != '%' {
			j := strings.IndexByte(format[i:], '%')
			if j < zero {
				b.WriteString(format[i:])
				break
			}
			b.WriteString(format[i : i+j])
			i += j
			continue
		}
		i++
		if i >= len(format) {
			return nil, typeErr("incomplete format")
		}
		var arg Value
		haveArg := false
		if format[i] == '(' {
			if dict == nil {
				return nil, typeErr("format requires a mapping")
			}
			depth := one
			j := i + 1
			for j < len(format) && depth > zero {
				switch format[j] {
				case '(':
					depth++
				case ')':
					depth--
				}
				j++
			}
			if depth > zero {
				return nil, typeErr("incomplete format key")
			}
			key := format[i+1 : j-1]
			v, ok := dict.Get(key)
			if !ok {
				return nil, typeErr("format key %s is missing", pyStrRepr(key))
			}
			arg, haveArg = v, true
			usedKey = true
			i = j
		}
		var flagMinus, flagPlus, flagSpace, flagAlt, flagZero bool
	flags:
		for i < len(format) {
			switch format[i] {
			case '-':
				flagMinus = true
			case '+':
				flagPlus = true
			case ' ':
				flagSpace = true
			case '#':
				flagAlt = true
			case '0':
				flagZero = true
			default:
				break flags
			}
			i++
		}
		width := -1
		if i < len(format) && format[i] == '*' {
			v, err := nextArg()
			if err != nil {
				return nil, err
			}
			w, ok := asInt(v)
			if !ok {
				return nil, typeErr("* wants int")
			}
			if w < zero {
				flagMinus = true
				w = -w
			}
			width = int(w)
			i++
		} else {
			start := i
			for i < len(format) && isDigit(format[i]) {
				i++
			}
			if i > start {
				width, _ = strconv.Atoi(format[start:i])
			}
		}
		if width > maxValueSize {
			return nil, tooLarge()
		}
		prec := -1
		if i < len(format) && format[i] == '.' {
			i++
			if i < len(format) && format[i] == '*' {
				v, err := nextArg()
				if err != nil {
					return nil, err
				}
				p, ok := asInt(v)
				if !ok {
					return nil, typeErr("* wants int")
				}
				prec = int(p)
				if prec < zero {
					prec = zero
				}
				i++
			} else {
				start := i
				for i < len(format) && isDigit(format[i]) {
					i++
				}
				prec, _ = strconv.Atoi("0" + format[start:i])
			}
		}
		if prec > maxValueSize {
			return nil, tooLarge()
		}
		for i < len(format) && (format[i] == 'h' || format[i] == 'l' || format[i] == 'L') {
			i++
		}
		if i >= len(format) {
			return nil, typeErr("incomplete format")
		}
		conv := format[i]
		i++
		if conv == '%' {
			b.WriteByte('%')
			continue
		}
		if !haveArg {
			v, err := nextArg()
			if err != nil {
				return nil, err
			}
			arg = v
		}
		if err := strictUndef(arg); err != nil {
			return nil, err
		}
		var body, sign, prefix string
		numeric := false
		switch conv {
		case 's', 'r', 'a':
			var s string
			var err error
			if conv == 's' {
				s, err = toStr(arg)
			} else {
				s, err = repr(arg)
			}
			if err != nil {
				return nil, err
			}
			if prec >= zero && utf8.RuneCountInString(s) > prec {
				s = string([]rune(s)[:prec])
			}
			body = s
		case 'd', 'i', 'u', 'o', 'x', 'X':
			var n int64
			if f, ok := arg.(float64); ok && (conv == 'd' || conv == 'i' || conv == 'u') {
				if math.IsInf(f, 0) || math.IsNaN(f) {
					return nil, typeErr("cannot convert float %s to integer", pyFloatRepr(f))
				}
				n = int64(f)
			} else if v, ok := asInt(arg); ok {
				n = v
			} else if conv == 'd' || conv == 'i' || conv == 'u' {
				return nil, typeErr("%%%c format: a real number is required, not %s", conv, typeName(arg))
			} else {
				return nil, typeErr("%%%c format: an integer is required, not %s", conv, typeName(arg))
			}
			numeric = true
			neg := n < zero
			u := uint64(n)
			if neg {
				u = uint64(-n)
			}
			switch conv {
			case 'o':
				body = strconv.FormatUint(u, eight)
				if flagAlt {
					prefix = "0o"
				}
			case 'x':
				body = strconv.FormatUint(u, sixteen)
				if flagAlt {
					prefix = "0x"
				}
			case 'X':
				body = strings.ToUpper(strconv.FormatUint(u, sixteen))
				if flagAlt {
					prefix = "0X"
				}
			default:
				body = strconv.FormatUint(u, ten)
			}
			if prec > len(body) {
				body = strings.Repeat("0", prec-len(body)) + body
			}
			sign = signOf(neg, flagPlus, flagSpace)
		case 'e', 'E', 'f', 'F', 'g', 'G':
			f, ok := asNum(arg)
			if !ok {
				return nil, typeErr("must be real number, not %s", typeName(arg))
			}
			numeric = true
			neg := math.Signbit(f)
			a := math.Abs(f)
			if prec < zero {
				prec = six
			}
			switch {
			case math.IsInf(a, 0):
				body = "inf"
				flagZero = false
			case math.IsNaN(a):
				body = "nan"
				neg = false
				flagZero = false
			default:
				body = formatFloat(a, conv|0x20, prec, flagAlt)
			}
			if conv == 'E' || conv == 'F' || conv == 'G' {
				body = strings.ToUpper(body)
			}
			sign = signOf(neg, flagPlus, flagSpace)
		case 'c':
			switch x := arg.(type) {
			case string:
				if utf8.RuneCountInString(x) != one {
					return nil, typeErr("%%c requires int or char")
				}
				body = x
			default:
				n, ok := asInt(arg)
				if !ok || n < zero || n > unicode.MaxRune {
					return nil, typeErr("%%c requires int or char")
				}
				body = string(rune(n))
			}
		default:
			return nil, typeErr("unsupported format character '%c'", conv)
		}
		total := sign + prefix + body
		n := utf8.RuneCountInString(total)
		switch {
		case width <= n:
			b.WriteString(total)
		case flagMinus:
			b.WriteString(total)
			b.WriteString(strings.Repeat(" ", width-n))
		case flagZero && numeric:
			b.WriteString(sign + prefix + strings.Repeat("0", width-n) + body)
		default:
			b.WriteString(strings.Repeat(" ", width-n))
			b.WriteString(total)
		}
	}
	if !single && idx < len(list) {
		return nil, typeErr("not all arguments converted during string formatting")
	}
	if single && dict == nil && idx == zero && len(list) == one {
		return nil, typeErr("not all arguments converted during string formatting")
	}
	_ = usedKey
	return b.String(), nil
}

func signOf(neg, plus, space bool) string {
	switch {
	case neg:
		return "-"
	case plus:
		return "+"
	case space:
		return " "
	}
	return ""
}

// formatFloat formats a non-negative finite float as C's %e, %f or %g.
func formatFloat(a float64, conv byte, prec int, alt bool) string {
	switch conv {
	case 'e':
		s := strconv.FormatFloat(a, 'e', prec, sixtyFour)
		if alt && prec == zero {
			m, e, _ := strings.Cut(s, "e")
			s = m + ".e" + e
		}
		return s
	case 'f':
		s := strconv.FormatFloat(a, 'f', prec, sixtyFour)
		if alt && prec == zero {
			s += "."
		}
		return s
	}
	// %g
	if prec == zero {
		prec = one
	}
	es := strconv.FormatFloat(a, 'e', prec-1, sixtyFour)
	_, expS, _ := strings.Cut(es, "e")
	exp, _ := strconv.Atoi(expS)
	var s string
	if exp >= -4 && exp < prec {
		s = strconv.FormatFloat(a, 'f', prec-1-exp, sixtyFour)
		if !alt {
			if strings.Contains(s, ".") {
				s = strings.TrimRight(s, "0")
				s = strings.TrimSuffix(s, ".")
			}
		} else if !strings.Contains(s, ".") {
			s += "."
		}
		return s
	}
	m, e, _ := strings.Cut(es, "e")
	if !alt {
		if strings.Contains(m, ".") {
			m = strings.TrimRight(m, "0")
			m = strings.TrimSuffix(m, ".")
		}
	} else if !strings.Contains(m, ".") {
		m += "."
	}
	return m + "e" + e
}

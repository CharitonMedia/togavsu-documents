package tmpl

import (
	"math"
	"math/big"
	"strings"
)

// Python arithmetic on template values.

func overflow() error { return typeErr("a number is too large") }

func addInt(a, b int64) (int64, error) {
	c := a + b
	if (c > a) != (b > zero) {
		return 0, overflow()
	}
	return c, nil
}

func mulInt(a, b int64) (int64, error) {
	if a == zero || b == zero {
		return 0, nil
	}
	c := a * b
	if c/b != a || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, overflow()
	}
	return c, nil
}

func unsupported(op string, a, b Value) error {
	return typeErr("unsupported operand type(s) for %s: '%s' and '%s'", op, typeName(a), typeName(b))
}

// binop applies + - * / // and % to two values.
func binop(op string, a, b Value) (Value, error) {
	if err := strictUndef(a, b); err != nil {
		return nil, err
	}
	if u, ok := a.(*Undefined); ok {
		return nil, undefErr(&Undefined{Name: u.Name, Hint: u.Hint})
	}
	if u, ok := b.(*Undefined); ok {
		return nil, undefErr(&Undefined{Name: u.Name, Hint: u.Hint})
	}
	ai, aInt := asInt(a)
	bi, bInt := asInt(b)
	af, aNum := asNum(a)
	bf, bNum := asNum(b)
	switch op {
	case "+":
		switch {
		case aInt && bInt:
			return addInt(ai, bi)
		case aNum && bNum:
			return af + bf, nil
		}
		switch x := a.(type) {
		case string:
			if y, ok := b.(string); ok {
				if err := checkSize(int64(len(x)) + int64(len(y))); err != nil {
					return nil, err
				}
				return x + y, nil
			}
			if !bNum {
				return nil, typeErr("can only concatenate str (not \"%s\") to str", typeName(b))
			}
		case List:
			if y, ok := b.(List); ok {
				if err := checkSize(int64(len(x)) + int64(len(y))); err != nil {
					return nil, err
				}
				out := make(List, 0, len(x)+len(y))
				return append(append(out, x...), y...), nil
			}
		case Tuple:
			if y, ok := b.(Tuple); ok {
				if err := checkSize(int64(len(x)) + int64(len(y))); err != nil {
					return nil, err
				}
				out := make(Tuple, 0, len(x)+len(y))
				return append(append(out, x...), y...), nil
			}
		}
	case "-":
		switch {
		case aInt && bInt:
			if bi == math.MinInt64 {
				return nil, overflow()
			}
			return addInt(ai, -bi)
		case aNum && bNum:
			return af - bf, nil
		}
	case "*":
		switch {
		case aInt && bInt:
			return mulInt(ai, bi)
		case aNum && bNum:
			return af * bf, nil
		case bInt:
			return repeat(a, bi)
		case aInt:
			return repeat(b, ai)
		}
	case "/":
		if aNum && bNum {
			if bf == zero {
				return nil, typeErr("division by zero")
			}
			if aInt && bInt {
				f, _ := new(big.Rat).SetFrac64(ai, bi).Float64()
				return f, nil
			}
			return af / bf, nil
		}
	case "//":
		switch {
		case aInt && bInt:
			if bi == zero {
				return nil, typeErr("integer division or modulo by zero")
			}
			if ai == math.MinInt64 && bi == -1 {
				return nil, overflow()
			}
			q, _ := intDivmod(ai, bi)
			return q, nil
		case aNum && bNum:
			if bf == zero {
				return nil, typeErr("float floor division by zero")
			}
			q, _ := floatDivmod(af, bf)
			return q, nil
		}
	case "%":
		if s, ok := a.(string); ok {
			return pyPercent(s, b)
		}
		switch {
		case aInt && bInt:
			if bi == zero {
				return nil, typeErr("integer division or modulo by zero")
			}
			_, m := intDivmod(ai, bi)
			return m, nil
		case aNum && bNum:
			if bf == zero {
				return nil, typeErr("float modulo")
			}
			_, m := floatDivmod(af, bf)
			return m, nil
		}
	}
	return nil, unsupported(op, a, b)
}

func repeat(seq Value, n int64) (Value, error) {
	if n < zero {
		n = zero
	}
	// An empty list repeated is still empty; stop here so a huge count doesn't loop
	// once per repeat.
	switch x := seq.(type) {
	case List:
		if len(x) == zero {
			return List{}, nil
		}
	case Tuple:
		if len(x) == zero {
			return Tuple{}, nil
		}
	}
	// Check the size before building it; len*n is worked out without overflowing.
	fits := func(l int) error {
		if n > zero && int64(l) > maxValueSize/n {
			return tooLarge()
		}
		return nil
	}
	switch x := seq.(type) {
	case string:
		if err := fits(len(x)); err != nil {
			return nil, err
		}
		return strings.Repeat(x, int(n)), nil
	case List:
		if err := fits(len(x)); err != nil {
			return nil, err
		}
		out := make(List, 0, int64(len(x))*n)
		for i := int64(0); i < n; i++ {
			out = append(out, x...)
		}
		return out, nil
	case Tuple:
		if err := fits(len(x)); err != nil {
			return nil, err
		}
		out := make(Tuple, 0, int64(len(x))*n)
		for i := int64(0); i < n; i++ {
			out = append(out, x...)
		}
		return out, nil
	}
	return nil, unsupported("*", seq, n)
}

// intDivmod is Python's divmod for ints: the quotient rounds down.
func intDivmod(a, b int64) (int64, int64) {
	q := a / b
	m := a % b
	if m != zero && (m < zero) != (b < zero) {
		q--
		m += b
	}
	return q, m
}

// floatDivmod is CPython's float_divmod.
func floatDivmod(vx, wx float64) (float64, float64) {
	mod := math.Mod(vx, wx)
	div := (vx - mod) / wx
	if mod != zero {
		if (wx < zero) != (mod < zero) {
			mod += wx
			div -= 1.0
		}
	} else {
		mod = math.Copysign(zero, wx)
	}
	var floordiv float64
	if div != zero {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		floordiv = math.Copysign(zero, vx/wx)
	}
	return floordiv, mod
}

// unop applies unary - and +.
func unop(op string, a Value) (Value, error) {
	if u, ok := a.(*Undefined); ok {
		return nil, undefErr(&Undefined{Name: u.Name, Hint: u.Hint})
	}
	if i, ok := asInt(a); ok {
		if op == "-" {
			if i == math.MinInt64 {
				return nil, overflow()
			}
			return -i, nil
		}
		return i, nil
	}
	if f, ok := a.(float64); ok {
		if op == "-" {
			return -f, nil
		}
		return f, nil
	}
	return nil, typeErr("bad operand type for unary %s: '%s'", op, typeName(a))
}

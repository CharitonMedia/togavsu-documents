package tmpl

import "strings"

// Jinja2 tests. "is" accepts defined, undefined and none (PRD 12.3); selectattr and
// rejectattr accept the wider list below, because the PRD leaves their tests to what
// the templates use and these are the ones Jinja2 ships that make sense on data.

type testFunc func(v Value, args []Value) (bool, error)

func isUndef(v Value) bool {
	_, ok := v.(*Undefined)
	return ok
}

func cmpTest(op string) testFunc {
	return func(v Value, args []Value) (bool, error) {
		if len(args) != one {
			return false, typeErr("the %s test needs one value to compare with", op)
		}
		switch op {
		case "==":
			return pyEq(v, args[0])
		case "!=":
			eq, err := pyEq(v, args[0])
			return !eq, err
		}
		return pyCompare(op, v, args[0])
	}
}

func modTest(want int64) testFunc {
	return func(v Value, args []Value) (bool, error) {
		r, err := binop("%", v, int64(two))
		if err != nil {
			return false, err
		}
		return pyEq(r, want)
	}
}

func caseTest(upper bool) testFunc {
	return func(v Value, _ []Value) (bool, error) {
		s, err := toStr(v)
		if err != nil {
			return false, err
		}
		cased := false
		for _, r := range s {
			if isCased(r) {
				cased = true
				if upper && strings.ToUpper(string(r)) != string(r) {
					return false, nil
				}
				if !upper && strings.ToLower(string(r)) != string(r) {
					return false, nil
				}
			}
		}
		return cased, nil
	}
}

var selectTests = map[string]testFunc{
	"defined":   func(v Value, _ []Value) (bool, error) { return !isUndef(v), nil },
	"undefined": func(v Value, _ []Value) (bool, error) { return isUndef(v), nil },
	"none": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(NoneType)
		return ok, nil
	},
	"true": func(v Value, _ []Value) (bool, error) {
		b, ok := v.(bool)
		return ok && b, nil
	},
	"false": func(v Value, _ []Value) (bool, error) {
		b, ok := v.(bool)
		return ok && !b, nil
	},
	"boolean": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(bool)
		return ok, nil
	},
	"integer": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(int64)
		return ok, nil
	},
	"float": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(float64)
		return ok, nil
	},
	"number": func(v Value, _ []Value) (bool, error) { return isNumber(v), nil },
	"string": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(string)
		return ok, nil
	},
	"mapping": func(v Value, _ []Value) (bool, error) {
		_, ok := v.(*Dict)
		return ok, nil
	},
	"iterable": func(v Value, _ []Value) (bool, error) {
		if err := strictUndef(v); err != nil {
			return false, err
		}
		switch v.(type) {
		case List, Tuple, string, *Dict, *generator, *Undefined:
			return true, nil
		}
		return false, nil
	},
	"sequence": func(v Value, _ []Value) (bool, error) {
		switch v.(type) {
		case List, Tuple, string, *Dict:
			return true, nil
		}
		return false, nil
	},
	"lower": caseTest(false),
	"upper": caseTest(true),
	"odd":   modTest(one),
	"even":  modTest(zero),
	"divisibleby": func(v Value, args []Value) (bool, error) {
		if len(args) != one {
			return false, typeErr("the divisibleby test needs a number")
		}
		r, err := binop("%", v, args[0])
		if err != nil {
			return false, err
		}
		return pyEq(r, int64(0))
	},
	"eq": cmpTest("=="), "equalto": cmpTest("=="), "==": cmpTest("=="),
	"ne": cmpTest("!="), "!=": cmpTest("!="),
	"lt": cmpTest("<"), "lessthan": cmpTest("<"), "<": cmpTest("<"),
	"le": cmpTest("<="), "<=": cmpTest("<="),
	"gt": cmpTest(">"), "greaterthan": cmpTest(">"), ">": cmpTest(">"),
	"ge": cmpTest(">="), ">=": cmpTest(">="),
	"in": func(v Value, args []Value) (bool, error) {
		if len(args) != one {
			return false, typeErr("the in test needs a list or text to look in")
		}
		return pyContains(v, args[0])
	},
}

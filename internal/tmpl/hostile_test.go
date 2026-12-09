package tmpl

import "testing"

// renderSafely renders src and turns a panic into a test failure, so one bad case
// doesn't stop the others.
func renderSafely(t *testing.T, src string) (out string, err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%q panicked: %v", src, r)
		}
	}()
	tpl, err := Parse("hostile", src)
	if err != nil {
		return "", err
	}
	return tpl.Render(nil)
}

// A slice step near the int64 limits must not overflow the index and panic. Python
// gives the same answers.
func TestSliceHugeStep(t *testing.T) {
	cases := map[string]string{
		`{{ "abc"[1:2:9223372036854775807] }}`:                         "b",
		`{{ "abc"[::9223372036854775807] }}`:                           "a",
		`{{ [1, 2, 3][::-9223372036854775807] }}`:                      "[3]",
		`{% set m = -9223372036854775807 - 1 %}{{ "abc"[::m] }}`:       "c",
		`{% set m = -9223372036854775807 - 1 %}{{ [1, 2, 3][2:0:m] }}`: "[3]",
		`{{ "abcdef"[5:0:-2] }}`:                                       "fdb",
		`{{ "abcdef"[0:6:4] }}`:                                        "ae",
	}
	for src, want := range cases {
		got, err := renderSafely(t, src)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
}

// The smallest int floor-divided by -1 doesn't fit in an int64; it must be an error,
// not a wrapped-around answer.
func TestFloorDivideOverflow(t *testing.T) {
	_, err := renderSafely(t, `{% set m = -9223372036854775807 - 1 %}{{ m // -1 }}`)
	if e := asError(t, err); e.Kind != KindRuntime {
		t.Errorf("kind %v: %v", e.Kind, err)
	}
}

// PRD 12.3 lists + - * / // and % and nothing else, so ** is refused at upload with
// the operator and its line named. It also kept 2 ** 99999999999 from running for
// minutes.
func TestPowerOperatorRefused(t *testing.T) {
	_, err := Parse("power.docx", "Fee\n{{ 2 ** 99999999999 }}")
	e := asError(t, err)
	if e.Kind != KindRefused || e.Tag != "**" || e.Pos.Line != 2 || e.Template != "power.docx" {
		t.Errorf("got %v %q line %d: %v", e.Kind, e.Tag, e.Pos.Line, err)
	}
}

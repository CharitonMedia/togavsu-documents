package tmpl

import (
	"strings"
	"testing"
	"unicode/utf8"
)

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

// A template comes from a firm's upload, so a short one must not panic, exhaust the
// stack or memory, or run without end. Each case here crashed, hung or ran out of
// memory before the limits in limits.go; each must now stop with a placed error.
func TestHostileTemplatesStop(t *testing.T) {
	deep := func(open, mid, close string, n int) string {
		return strings.Repeat(open, n) + mid + strings.Repeat(close, n)
	}
	parseErrors := map[string]string{
		"brackets":        "{{ " + deep("(", "1", ")", 200000) + " }}",
		"lists":           "{{ " + deep("[", "", "]", 200000) + " }}",
		"unary minus":     "{{ " + strings.Repeat("-", 200000) + "1 }}",
		"not chain":       "{{ " + strings.Repeat("not ", 200000) + "1 }}",
		"else chain":      "{{ 1" + strings.Repeat(" if 0 else 1", 200000) + " }}",
		"plus chain":      "{{ 1" + strings.Repeat("+1", 200000) + " }}",
		"filter chain":    "{{ 1" + strings.Repeat("|abs", 200000) + " }}",
		"attribute chain": "{{ x" + strings.Repeat(".a", 200000) + " }}",
		"nested ifs":      deep("{% if true %}", "x", "{% endif %}", 200000),
		"nested fors":     deep("{% for a in b %}", "x", "{% endfor %}", 200000),
	}
	for name, src := range parseErrors {
		tpl, err := Parse("deep.docx", src)
		e := asError(t, err)
		if e.Msg != nestingMsg || e.Template != "deep.docx" {
			t.Errorf("%s: %v", name, err)
		}
		// A caller that renders or inspects the broken template anyway must not crash.
		tpl.Inspect()
		if _, err := tpl.Render(nil); err != nil {
			t.Errorf("%s: rendering the emptied template: %v", name, err)
		}
	}

	renderErrors := map[string]string{
		"text repeat overflow":   `{{ "ab" * 4611686018427387904 }}`,
		"list repeat":            `{{ [1] * 100000000000 }}`,
		"format width":           `{{ "%999999999d"|format(1) }}`,
		"format star width":      `{{ "%*d"|format(999999999999, 1) }}`,
		"format precision":       `{{ "%.999999999f"|format(1.5) }}`,
		"format long width":      `{{ "%99999999999999999999d"|format(1) }}`,
		"percent width":          `{{ "%999999999s" % "a" }}`,
		"replace empty":          `{{ ("a" * 1000000).replace("", "xxxxxxxxxx") }}`,
		"replace filter":         `{{ ("a" * 1000000)|replace("a", "xxxxxxxxxx") }}`,
		"join":                   `{{ (["a" * 1000000] * 5)|join("x") }}`,
		"doubling text":          `{% set ns = namespace(a="x") %}{% for i in "x" * 100 %}{% set ns.a = ns.a ~ ns.a %}{% endfor %}`,
		"doubling list":          `{% set ns = namespace(a=[1]) %}{% for i in "x" * 100 %}{% set ns.a = ns.a + ns.a %}{% endfor %}`,
		"nested shared lists":    `{% set a = [1] * 1000 %}{% set b = [a] * 1000 %}{% set c = [b] * 1000 %}`,
		"namespace in itself":    `{% set ns = namespace(a=1) %}{% set ns.a = ns %}{{ ns }}`,
		"namespace in a list":    `{% set ns = namespace(a=1) %}{% set l = [ns] %}`,
		"namespace in namespace": `{% set ns = namespace(a=1) %}{% set m = namespace(x=ns) %}`,
		"growing nesting":        `{% set ns = namespace(a=[]) %}{% for i in "x" * 2000 %}{% set ns.a = [ns.a] %}{% endfor %}{{ ns.a }}`,
		"loops in loops":         `{% set a = "x" * 1000000 %}{% for x in a %}{% for y in a %}{% endfor %}{% endfor %}`,
		"long read in a loop":    `{% set a = "x" * 4000000 %}{% for x in "x" * 2600 %}{{ "y" in a }}{% endfor %}`,
		"test per item":          `{% set a = [1] * 4000 %}{% set b = [[1] * 4000] * 1000 %}{{ b|selectattr("0", "in", b)|list|length }}`,
		"huge output":            `{% set a = "x" * 3000 %}{% for x in a %}{% for y in a %}{{ a }}{% endfor %}{% endfor %}`,
	}
	for name, src := range renderErrors {
		_, err := renderSafely(t, src)
		e := asError(t, err)
		if e.Kind != KindRuntime || e.Template != "hostile" || e.Pos.Line != 1 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The limits sit far above what a document needs: Jinja2-sized nesting, large lists
// and long loops still render.
func TestLimitsLeaveRealTemplatesAlone(t *testing.T) {
	cases := map[string]string{
		"{{ " + strings.Repeat("(", 90) + "1" + strings.Repeat(")", 90) + " }}":          "1",
		strings.Repeat("{% if true %}", 90) + "deep" + strings.Repeat("{% endif %}", 90): "deep",
		"{{ 1" + strings.Repeat("+1", 299) + " }}":                                       "300",
		`{{ ([1] * 1000000)|length }}`:                                                   "1000000",
		`{% for p in "x" * 300 %}{% for c in "x" * 300 %}{% endfor %}{% endfor %}ok`:     "ok",
		`{{ ("ab" * 1000000)|length }}`:                                                  "2000000",
	}
	for src, want := range cases {
		got, err := renderSafely(t, src)
		if err != nil || got != want {
			label := src
			if len(label) > 60 {
				label = label[:60]
			}
			t.Errorf("%s: got %q, %v; want %q", label, got, err, want)
		}
	}
}

// Error positions on a very long line are found without counting from the line's start
// each time, and match a direct count.
func TestColumnsOnLongLines(t *testing.T) {
	src := strings.Repeat("é{{ 1 }}", 5000) + "{{ nope }}"
	tpl := mustParse(t, "long", src)
	_, err := tpl.Render(nil)
	e := asError(t, err)
	want := utf8.RuneCountInString(src[:strings.Index(src, "{{ nope")]) + 1
	if e.Pos.Col != want+3 && e.Pos.Col != want {
		t.Errorf("column %d, want %d (or the name's %d)", e.Pos.Col, want, want+3)
	}
	for _, off := range []int{0, 63, 64, 65, len(src) - 1, len(src)} {
		got := tpl.Pos(off).Col
		if exp := utf8.RuneCountInString(src[:off]) + 1; got != exp {
			t.Errorf("offset %d: column %d, want %d", off, got, exp)
		}
	}
}

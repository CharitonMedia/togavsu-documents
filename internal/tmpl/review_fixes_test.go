package tmpl

import (
	"reflect"
	"testing"
)

// Text or a list repeated by a count near the int64 limit must stop with the same
// placed size error as any other repeat that is too large, never overflow the size
// check and panic in strings.Repeat or loop without end.
func TestRepeatByHugeCountStops(t *testing.T) {
	cases := []string{
		`{{ 'aa' * 9223372036854775807 }}`,
		`{{ 9223372036854775807 * 'aa' }}`,
		`{{ 'a' * 9223372036854775807 }}`,
		`{{ [1, 2] * 9223372036854775807 }}`,
		`{{ (1, 2) * 9223372036854775807 }}`,
	}
	for _, src := range cases {
		_, err := renderSafely(t, "Fee\n"+src)
		e := asError(t, err)
		if e.Kind != KindRuntime || e.Template != "hostile" || e.Pos.Line != 2 || e.Msg != errTooLarge.(*pyError).msg {
			t.Errorf("%s: %v %q line %d", src, e.Kind, e.Msg, e.Pos.Line)
		}
	}
}

// Nothing repeated any number of times is still nothing, and comes back at once
// instead of looping once per repeat.
func TestRepeatEmptyByHugeCount(t *testing.T) {
	empties := map[string]string{
		`{{ '' * 9223372036854775807 }}`:            "",
		`{{ ([] * 9223372036854775807)|length }}`:   "0",
		`{{ (() * 9223372036854775807)|length }}`:   "0",
		`{{ ([1] * -9223372036854775807)|length }}`: "0",
	}
	for src, want := range empties {
		got, err := renderSafely(t, src)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
}

// A huge positive step added to a start past zero must not wrap negative. Jinja2 3.1.2
// renders [2] and "b" for these.
func TestSliceHugeStepFromNonzeroStart(t *testing.T) {
	cases := map[string]string{
		`{{ [1,2,3][1::9223372036854775807] }}`:  "[2]",
		`{{ "abc"[1::9223372036854775807] }}`:    "b",
		`{{ (1,2,3)[2::9223372036854775807] }}`:  "(3,)",
		`{{ [1,2,3][-2::9223372036854775807] }}`: "[2]",
		`{{ [1,2,3][1:3:9223372036854775806] }}`: "[2]",
	}
	for src, want := range cases {
		got, err := renderSafely(t, src)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
}

// A name set on only some paths through an if may still come from outside, as Jinja2
// scopes it, so Inspect reports it. After a conditional a name counts as set by the
// template only when every path sets it. A for loop's body and else don't set names
// for what follows the loop.
func TestInspectLocalsPerBranch(t *testing.T) {
	cases := map[string][]string{
		// The else branch reads recipient from outside.
		`{% if flag %}{% set recipient = 'local' %}{% else %}{{ recipient }}{% endif %}`: {"flag", "recipient"},
		// Set on one path only, so the read after the if may come from outside.
		`{% if flag %}{% set recipient = 'local' %}{% endif %}{{ recipient }}`:   {"flag", "recipient"},
		`{% if a %}{% set r = 1 %}{% elif b %}{% set r = 2 %}{% endif %}{{ r }}`: {"a", "b", "r"},
		// An elif branch doesn't see what an earlier branch set.
		`{% if a %}{% set r = 1 %}{% elif r %}x{% endif %}`: {"a", "r"},
		// Every path sets it, so it is the template's own.
		`{% if flag %}{% set r = 1 %}{% else %}{% set r = 2 %}{% endif %}{{ r }}`:                         {"flag"},
		`{% if a %}{% set r = 1 %}{% elif b %}{% set r = 2 %}{% else %}{% set r = 3 %}{% endif %}{{ r }}`: {"a", "b"},
		// Nested conditionals: the inner if sets r on every path, the outer on one.
		`{% if a %}{% if b %}{% set r = 1 %}{% else %}{% set r = 2 %}{% endif %}{% else %}{% set r = 3 %}{% endif %}{{ r }}`: {"a", "b"},
		`{% if a %}{% if b %}{% set r = 1 %}{% endif %}{% else %}{% set r = 3 %}{% endif %}{{ r }}`:                          {"a", "b", "r"},
		// Within one branch, a set counts from there on.
		`{% if a %}{% set r = 1 %}{{ r }}{% endif %}`: {"a"},
		// Inside a loop body the same rule holds.
		`{% for i in items %}{% if i %}{% set r = 1 %}{% else %}{{ r }}{% endif %}{% endfor %}`:                {"items", "r"},
		`{% for i in items %}{% if i %}{% set r = 1 %}{% else %}{% set r = 2 %}{% endif %}{{ r }}{% endfor %}`: {"items"},
		// A loop's body and its else don't set names for after the loop.
		`{% for i in items %}{% set r = 1 %}{% endfor %}{{ r }}`:                          {"items", "r"},
		`{% for i in items %}{% else %}{% set r = 1 %}{% endfor %}{{ r }}`:                {"items", "r"},
		`{% for i in items %}{% set r = 1 %}{% else %}{% set r = 2 %}{% endfor %}{{ r }}`: {"items", "r"},
		// A set before the conditional still counts inside and after it.
		`{% set r = 0 %}{% if a %}{% set r = 1 %}{% else %}{{ r }}{% endif %}{{ r }}`: {"a"},
	}
	for src, want := range cases {
		got := mustParse(t, "i", src).Inspect().RootNames()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: roots %q, want %q", src, got, want)
		}
	}
}

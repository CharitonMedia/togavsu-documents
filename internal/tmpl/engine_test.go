package tmpl

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func mustParse(t *testing.T, name, src string) *Template {
	t.Helper()
	tpl, err := Parse(name, src)
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	return tpl
}

func render(t *testing.T, src string, vars map[string]any) string {
	t.Helper()
	out, err := mustParse(t, "t.docx", src).Render(vars)
	if err != nil {
		t.Fatalf("Render(%q): %v", src, err)
	}
	return out
}

func asError(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("want an error, got none")
	}
	var list ErrorList
	if errors.As(err, &list) {
		return list[0]
	}
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error is %T, want *Error or ErrorList: %v", err, err)
	}
	return e
}

// MOD-TPL-08 (text level): an undefined name stops rendering and the error names the
// template, the name and the opening words of its paragraph; default() on the same
// name renders the fallback.
func TestUndefinedNameStopsWithContext(t *testing.T) {
	src := "Opening line.\nThe client, {{ client.full_name }}, lives at {{ client.home_address }} in Testcounty today.\n"
	tpl := mustParse(t, "Engagement Letter.docx", src)
	vars := map[string]any{"client": map[string]any{"full_name": "Avery Sample"}}
	_, err := tpl.Render(vars)
	e := asError(t, err)
	if e.Kind != KindUndefined {
		t.Fatalf("kind = %v, want undefined", e.Kind)
	}
	if e.Template != "Engagement Letter.docx" || e.Name != "client.home_address" {
		t.Errorf("template %q name %q", e.Template, e.Name)
	}
	if e.Pos.Line != 2 || e.Pos.Seg != 1 {
		t.Errorf("pos = %+v, want line 2, segment 1", e.Pos)
	}
	if e.Context != "The client, {{ client.full_name }}, lives at {{ ..." {
		t.Errorf("context = %q", e.Context)
	}
	msg := err.Error()
	for _, want := range []string{"Engagement Letter.docx", "client.home_address", "The client,"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}

	out := render(t, "At {{ client.home_address|default('an address to be given') }}.", vars)
	if out != "At an address to be given." {
		t.Errorf("default() = %q", out)
	}
	if out := render(t, "{{ missing is defined }} {{ missing is not defined }}", nil); out != "False True" {
		t.Errorf("is defined = %q", out)
	}
	_, err = mustParse(t, "x", "{{ plain_missing }}").Render(nil)
	if e := asError(t, err); e.Name != "plain_missing" || !strings.Contains(e.Msg, `"plain_missing" isn't defined`) {
		t.Errorf("plain name error: %+v", e)
	}
}

// MOD-TPL-09 (text level): {% macro %} and the other left-out tags are refused when the
// template is read, naming the tag and where it is.
func TestRefusedTags(t *testing.T) {
	cases := []struct {
		src, tag string
		line     int
	}{
		{"Intro\n{% macro sig(name) %}{{ name }}{% endmacro %}\n", "macro", 2},
		{"{% include 'other.docx' %}", "include", 1},
		{"a\nb\n{% extends 'base' %}", "extends", 3},
		{"{% call x() %}y{% endcall %}", "call", 1},
		{"{% raw %}{{ x }}{% endraw %}", "raw", 1},
		{"{{ name|wordwrap(5) }}", "|wordwrap", 1},
		{"{{ x is odd }}", "is odd", 1},
		{"{{ x.items() }}", ".items()", 1},
		{"{{ {'a': 1} }}", "{", 1},
		{"{% for x in xs %}{{ loop.revindex }}{% endfor %}", "loop.revindex", 1},
		{"{% for x in xs if x %}{% endfor %}", "for", 1},
		{"{% set x %}y{% endset %}", "set", 1},
	}
	for _, c := range cases {
		_, err := Parse("Will.docx", c.src)
		e := asError(t, err)
		if e.Kind != KindRefused || e.Tag != c.tag || e.Pos.Line != c.line {
			t.Errorf("%q: got kind %v tag %q line %d (%v), want refused %q line %d", c.src, e.Kind, e.Tag, e.Pos.Line, err, c.tag, c.line)
		}
		if !strings.Contains(err.Error(), "Will.docx") {
			t.Errorf("%q: message lacks the template name: %v", c.src, err)
		}
	}
	_, err := Parse("Will.docx", "Article One\n{% macro sig() %}x{% endmacro %}")
	if e := asError(t, err); e.Context != "Article One" && !strings.Contains(e.Context, "macro") {
		t.Errorf("macro context = %q", e.Context)
	}
}

func TestParseReportsEveryProblem(t *testing.T) {
	src := "{% if x %}\n{{ a|nofilter }}\n{% include 'b' %}\n{{ (1 + }}\n"
	_, err := Parse("Many.docx", src)
	var list ErrorList
	if !errors.As(err, &list) {
		t.Fatalf("want ErrorList, got %T: %v", err, err)
	}
	var lines []int
	for _, e := range list {
		lines = append(lines, e.Pos.Line)
	}
	if len(list) < 4 {
		t.Fatalf("want at least 4 problems (filter, include, syntax, unclosed if), got %d: %v", len(list), err)
	}
	for i := 1; i < len(lines); i++ {
		if lines[i] < lines[i-1] {
			t.Errorf("errors not in source order: %v", lines)
		}
	}
	kinds := map[ErrorKind]bool{}
	for _, e := range list {
		kinds[e.Kind] = true
	}
	if !kinds[KindRefused] || !kinds[KindSyntax] {
		t.Errorf("want refused and syntax errors, got %v", err)
	}
}

func TestSyntaxErrors(t *testing.T) {
	for _, src := range []string{
		"{% if x %}no end",
		"{% for x in %}{% endfor %}",
		"{{ x",
		"{# never closed",
		"{% endif %}",
		"{% if x %}{% endfor %}",
		"{{ 'unterminated }}",
		"{% if %}{% endif %}",
		"{{ x[1:2:3:4] }}",
		"{% else %}",
	} {
		_, err := Parse("s", src)
		if err == nil {
			t.Errorf("%q: want a syntax error", src)
			continue
		}
		if e := asError(t, err); e.Kind != KindSyntax {
			t.Errorf("%q: kind %v: %v", src, e.Kind, err)
		}
	}
}

// PRD 12.3: existing {{name}} tokens keep working.
func TestOldTokens(t *testing.T) {
	out := render(t, "{{client_full_name}} / {{ matter_number }}", map[string]any{
		"client_full_name": "Avery Sample", "matter_number": "2026-0001",
	})
	if out != "Avery Sample / 2026-0001" {
		t.Errorf("got %q", out)
	}
}

// PRD 12.3 pronoun rule: Male and Female match DocForge; any other non-empty value gives
// they, them, their or themselves; empty gives empty.
func TestPronounTheyForms(t *testing.T) {
	src := "{{ p|pronoun('subject') }} {{ p|pronoun('object') }} {{ p|pronoun('possessive') }} {{ p|pronoun('reflexive') }}"
	cases := map[string]string{
		"Male":       "he him his himself",
		"Female":     "she her her herself",
		"Nonbinary":  "they them their themselves",
		"Not stated": "they them their themselves",
	}
	for g, want := range cases {
		if got := render(t, src, map[string]any{"p": map[string]any{"gender": g}}); got != want {
			t.Errorf("gender %q: got %q, want %q", g, got, want)
		}
	}
	if got := render(t, src, map[string]any{"p": map[string]any{"full_name": "Riley Placeholder"}}); got != "they them their themselves" {
		t.Errorf("no gender: %q", got)
	}
	if got := render(t, src, map[string]any{"p": ""}); got != "   " {
		t.Errorf("empty: %q", got)
	}
}

func TestSegmentsAndPieces(t *testing.T) {
	segs := []string{
		"Dear {{ client.first_name }},",
		"{% if children %}",
		"Your children are:",
		"{% for c in children %}",
		"{{ c }}{{ ',' if not loop.last }}",
		"{% endfor %}",
		"{% endif %}",
		"",
		"{{ notes }}",
		"Sincerely,",
	}
	tpl, err := ParseSegments("Letter.docx", segs, Options{})
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]any{
		"client":   map[string]any{"first_name": "Avery"},
		"children": []any{"Child One", "Child Two"},
		"notes":    "",
	}
	pieces, err := tpl.RenderPieces(vars)
	if err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	var paras []string
	var cur strings.Builder
	var breakSegs []int
	for _, p := range pieces {
		joined.WriteString(p.Text)
		if p.Kind == PieceBreak {
			paras = append(paras, cur.String())
			breakSegs = append(breakSegs, p.Pos.Seg)
			cur.Reset()
			continue
		}
		cur.WriteString(p.Text)
	}
	paras = append(paras, cur.String())
	want := []string{"Dear Avery,", "Your children are:", "Child One,", "Child Two", "", "", "Sincerely,"}
	if !reflect.DeepEqual(paras, want) {
		t.Errorf("paragraphs = %q, want %q", paras, want)
	}
	if !reflect.DeepEqual(breakSegs, []int{0, 2, 4, 4, 7, 8}) {
		t.Errorf("break segments = %v", breakSegs)
	}
	plain, _ := tpl.Render(vars)
	if plain != joined.String() {
		t.Errorf("Render and pieces differ: %q vs %q", plain, joined.String())
	}
	for _, p := range pieces {
		if p.Kind == PieceValue && p.Text == "Avery" && (p.Pos.Seg != 0 || p.Pos.SegOff != 5) {
			t.Errorf("value position = %+v", p.Pos)
		}
	}

	kinds := tpl.SegmentKinds()
	wantKinds := []SegmentKind{SegText, SegControl, SegText, SegControl, SegExpr, SegControl, SegControl, SegEmpty, SegExpr, SegText}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Errorf("segment kinds = %v, want %v", kinds, wantKinds)
	}

	// A line break inside a segment is text, not a boundary.
	tpl2, err := ParseSegments("x", []string{"one\r\ntwo {{ a }}", "three"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pieces, err = tpl2.RenderPieces(map[string]any{"a": 1})
	if err != nil {
		t.Fatal(err)
	}
	breaks := 0
	for _, p := range pieces {
		if p.Kind == PieceBreak {
			breaks++
		}
	}
	if breaks != 1 {
		t.Errorf("breaks = %d, want 1", breaks)
	}
}

func TestInspect(t *testing.T) {
	src := "{{ client.full_name }} {{ matter.number }}\n" +
		"{% set greeting = 'Hi' %}{{ greeting }}\n" +
		"{% for c in parties_by_role.child %}\n" +
		"{{ c.full_name }} {{ loop.index }} {{ client.full_name }}\n" +
		"{% endfor %}\n" +
		"{% if answers.has_children and missing is defined %}x{% endif %}\n" +
		"{% set ns = namespace(n=0) %}{% set ns.n = ns.n + 1 %}\n"
	r := mustParse(t, "i", src).Inspect()
	var paths []string
	for _, n := range r.Names {
		paths = append(paths, n.Path)
	}
	want := []string{"client.full_name", "matter.number", "parties_by_role.child", "answers.has_children", "missing"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("names = %q, want %q", paths, want)
	}
	if len(r.Names[0].At) != 2 || r.Names[0].At[1].Line != 4 {
		t.Errorf("client.full_name uses = %+v", r.Names[0].At)
	}
	if got := r.RootNames(); !reflect.DeepEqual(got, []string{"answers", "client", "matter", "missing", "parties_by_role"}) {
		t.Errorf("roots = %q", got)
	}
	var kinds []string
	for _, b := range r.Blocks {
		kinds = append(kinds, b.Kind)
	}
	if !reflect.DeepEqual(kinds, []string{"set", "for", "if", "set", "set"}) {
		t.Errorf("blocks = %q", kinds)
	}
	if r.Blocks[1].Pos.Line != 3 || r.Blocks[1].End.Line != 5 || r.Blocks[1].Header != "{% for c in parties_by_role.child %}" {
		t.Errorf("for block = %+v", r.Blocks[1])
	}
}

func TestSlots(t *testing.T) {
	if _, err := Parse("s", "{{slot:signature}}"); err == nil {
		t.Error("a slot must be refused when Slots is off")
	}
	tpl, err := ParseOptions("s", "Signed: {{ slot:signature }}\n{{ slot:date_1 }}", Options{Slots: true})
	if err != nil {
		t.Fatal(err)
	}
	r := tpl.Inspect()
	if len(r.Slots) != 2 || r.Slots[0].Name != "signature" || r.Slots[1].Pos.Line != 2 {
		t.Errorf("slots = %+v", r.Slots)
	}
	if _, err := tpl.Render(nil); err == nil {
		t.Error("an unfilled slot must stop rendering")
	}
}

func TestFromGoAndJSON(t *testing.T) {
	type person struct{ N int }
	n := 3
	cases := []struct {
		in   any
		want string
	}{
		{nil, "None"},
		{7, "7"},
		{int32(7), "7"},
		{float32(1.5), "1.5"},
		{[]string{"a", "b"}, "['a', 'b']"},
		{map[string]any{"b": 1, "a": 2}, "{'a': 2, 'b': 1}"},
		{map[string]string{"k": "v"}, "{'k': 'v'}"},
		{[]int{1, 2}, "[1, 2]"},
		{&n, "3"},
		{(*int)(nil), "None"},
	}
	for _, c := range cases {
		if got := render(t, "{{ v }}", map[string]any{"v": c.in}); got != c.want {
			t.Errorf("FromGo(%#v) printed %q, want %q", c.in, got, c.want)
		}
	}
	v, err := FromJSON([]byte(`{"z": 1, "a": [1.0, 2, "x", null, true], "m": {"y": 1, "b": 2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := render(t, "{{ v }}", map[string]any{"v": v}); got != "{'z': 1, 'a': [1.0, 2, 'x', None, True], 'm': {'y': 1, 'b': 2}}" {
		t.Errorf("FromJSON kept order wrong: %q", got)
	}
	if _, err := FromJSON([]byte(`{} {}`)); err == nil {
		t.Error("extra JSON data must be an error")
	}
	_ = person{}
}

func TestRuntimeErrorsArePlaced(t *testing.T) {
	cases := map[string]ErrorKind{
		"{{ 1 / 0 }}":            KindRuntime,
		"{{ 'a' + 1 }}":          KindRuntime,
		"{{ '%d'|format('x') }}": KindRuntime,
		"{{ [1][5] }}":           KindUndefined,
	}
	for src, kind := range cases {
		_, err := mustParse(t, "r", "first line\n"+src).Render(nil)
		e := asError(t, err)
		if e.Kind != kind || e.Pos.Line != 2 {
			t.Errorf("%q: kind %v line %d: %v", src, e.Kind, e.Pos.Line, err)
		}
	}
}

// Iterating a list in a filter must never change the caller's data.
func TestFiltersDoNotChangeInput(t *testing.T) {
	people := []any{map[string]any{"n": "a"}, map[string]any{"n": "b"}}
	out := render(t, "{{ ps|join(',', attribute='n') }} {{ ps|map(attribute='n')|join }} {{ ps|length }} {{ ps[0].n }}", map[string]any{"ps": people})
	if out != "a,b ab 2 a" {
		t.Errorf("got %q", out)
	}
}

// A block tag that ends a segment takes the segment boundary with it (trim_blocks), so
// the next segment's text joins this one, exactly as Jinja2 joins the lines. The DOCX
// lane relies on this being reported as no PieceBreak.
func TestBlockTagEndingSegmentJoinsNext(t *testing.T) {
	tpl, err := ParseSegments("j", []string{"a{% if true %}b{% endif %}", "c"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pieces, err := tpl.RenderPieces(nil)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, p := range pieces {
		if p.Kind == PieceBreak {
			t.Errorf("unexpected break at %+v", p.Pos)
		}
		b.WriteString(p.Text)
	}
	if b.String() != "abc" {
		t.Errorf("got %q", b.String())
	}
}

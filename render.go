package documents

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// Filling a template from the values (PRD 12.5). This is the interim fill the value
// builder needs: {{ name }} with dotted attributes and [index] steps, and a for block
// whose opening and closing tags are each alone in a body paragraph, repeating the
// paragraphs and tables between them once per item. The template engine lane's
// renderer replaces it with the whole language of PRD 12.3; until then any other
// block tag is refused by name, never printed.
//
// A 1.x {{token}} reads the same value it always has and is written the same way, into
// the run where it began, so a 1.x template's output does not change (MOD-TPL-02).

// undefinedError is a name the template uses that has no value for this viewer and
// matter. Generation stops and names it, the template and the paragraph.
type undefinedError struct {
	Name string
	Para string
}

func (e *undefinedError) Error() string {
	return e.Name + " has no value here (in the paragraph starting " + strconv.Quote(e.Para) + ")"
}

// tagError is a block tag this fill can't render.
type tagError struct {
	Tag  string
	Para string
}

func (e *tagError) Error() string {
	if e.Tag == "endfor" {
		return "an endfor has no for before it (in the paragraph starting " + strconv.Quote(e.Para) + ")"
	}
	if e.Tag == "for" {
		return "a for block must open and close in whole body paragraphs, not nested in another for block (in the paragraph starting " + strconv.Quote(e.Para) + ")"
	}
	return "the tag " + e.Tag + " can't be used yet (in the paragraph starting " + strconv.Quote(e.Para) + ")"
}

// openingWords is the start of a paragraph's text as the template holds it: the first
// eight words.
func openingWords(para string) string {
	f := strings.Fields(para)
	if len(f) > paraWords {
		f = f[:paraWords]
	}
	return strings.Join(f, " ")
}

// scope is the values a fill reads: a for block's item and loop on top of the run's
// values.
type scope struct {
	vars   map[string]any
	parent *scope
}

func (s *scope) get(root string) (any, bool) {
	for c := s; c != nil; c = c.parent {
		if v, ok := c.vars[root]; ok {
			return v, true
		}
	}
	return nil, false
}

// lookup follows a path such as client.custom.school or parties[0].full_name.
func (s *scope) lookup(path string) (any, bool) {
	root, rest := splitRoot(path)
	v, ok := s.get(root)
	if !ok {
		return nil, false
	}
	for rest != "" {
		switch rest[0] {
		case '.':
			rest = rest[one:]
			end := strings.IndexAny(rest, ".[")
			if end == -one {
				end = len(rest)
			}
			key := rest[:end]
			rest = rest[end:]
			m, isMap := v.(map[string]any)
			if !isMap {
				return nil, false
			}
			if v, ok = m[key]; !ok {
				return nil, false
			}
		case '[':
			end := strings.IndexByte(rest, ']')
			if end == -one {
				return nil, false
			}
			n, err := strconv.Atoi(rest[one:end])
			rest = rest[end+one:]
			list, isList := v.([]any)
			if err != nil || !isList {
				return nil, false
			}
			if n < zero {
				n += len(list)
			}
			if n < zero || n >= len(list) {
				return nil, false
			}
			v = list[n]
		default:
			return nil, false
		}
	}
	return v, true
}

// renderDoc fills every text part of d from vals. It stops at the first name that has
// no value or tag it can't render, and leaves d as it was.
func renderDoc(d *docx, vals map[string]any) error {
	top := &scope{vars: vals}
	out := map[string][]byte{}
	for _, n := range d.textParts() {
		x := string(d.parts[n])
		var err error
		if n == documentPart {
			x, err = renderBody(x, top)
		} else {
			x, err = renderFragment(x, top)
		}
		if err != nil {
			return err
		}
		out[n] = []byte(x)
	}
	for n, b := range out {
		d.parts[n] = b
	}
	return nil
}

// renderBody fills the main body one top-level element at a time, expanding for blocks.
func renderBody(x string, top *scope) (string, error) {
	_, bodyClose, kids, err := bodyChildren(x)
	if err != nil {
		return renderFragment(x, top)
	}
	var sb strings.Builder
	cursor := zero
	for i := zero; i < len(kids); i++ {
		k := kids[i]
		text := ""
		if k.name == "w:p" {
			text = joinedText(x[k.start:k.end])
		}
		m := forRe.FindStringSubmatch(text)
		if m == nil {
			if endforRe.MatchString(text) {
				return "", &tagError{Tag: "endfor", Para: openingWords(text)}
			}
			continue
		}
		// The block: every element up to the matching endfor paragraph.
		end := -one
		for j := i + one; j < len(kids); j++ {
			if kids[j].name != "w:p" {
				continue
			}
			t := joinedText(x[kids[j].start:kids[j].end])
			if forRe.MatchString(t) {
				return "", &tagError{Tag: "for", Para: openingWords(t)}
			}
			if endforRe.MatchString(t) {
				end = j
				break
			}
		}
		if end == -one {
			return "", &tagError{Tag: "for", Para: openingWords(text)}
		}
		before, err := renderFragment(x[cursor:k.start], top)
		if err != nil {
			return "", err
		}
		sb.WriteString(before)
		list, ok := top.lookup(m[firstGroup+one])
		if !ok {
			return "", &undefinedError{Name: m[firstGroup+one], Para: openingWords(text)}
		}
		items, err := iterable(list, m[firstGroup+one], text)
		if err != nil {
			return "", err
		}
		inner := ""
		if end > i+one {
			inner = x[kids[i+one].start:kids[end-one].end]
		}
		for idx, item := range items {
			loop := map[string]any{"index": int64(idx + one), "index0": int64(idx), "first": idx == zero,
				"last": idx == len(items)-one, "length": int64(len(items))}
			body, err := renderFragment(inner, &scope{vars: map[string]any{m[firstGroup]: item, "loop": loop}, parent: top})
			if err != nil {
				return "", err
			}
			sb.WriteString(body)
		}
		cursor = kids[end].end
		i = end
	}
	rest, err := renderFragment(x[cursor:bodyClose], top)
	if err != nil {
		return "", err
	}
	sb.WriteString(rest)
	sb.WriteString(x[bodyClose:])
	return sb.String(), nil
}

// iterable is what a for block walks: a list's items, an object's keys in order, or
// the characters of text, as Jinja2 walks them.
func iterable(v any, name, para string) ([]any, error) {
	switch t := v.(type) {
	case []any:
		return t, nil
	case map[string]any:
		var keys []string
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]any, zero, len(keys))
		for _, k := range keys {
			out = append(out, k)
		}
		return out, nil
	case string:
		var out []any
		for _, r := range t {
			out = append(out, string(r))
		}
		return out, nil
	}
	return nil, &undefinedError{Name: name + " (not a list)", Para: openingWords(para)}
}

// renderFragment fills the expressions in a piece of a part. A block tag left over is
// one this fill can't render, and is refused by name.
func renderFragment(x string, sc *scope) (string, error) {
	for _, para := range paragraphTexts(x) {
		if m := tagRe.FindStringSubmatch(para); m != nil {
			return "", &tagError{Tag: m[firstGroup], Para: openingWords(para)}
		}
	}
	var first error
	out := fillMatches(x, exprRe, func(name, para string) (string, bool) {
		if strings.HasPrefix(name, "slot:") {
			return "", false
		}
		v, ok := sc.lookup(name)
		if !ok {
			if first == nil {
				first = &undefinedError{Name: name, Para: openingWords(para)}
			}
			return "", false
		}
		return pyText(v), true
	})
	if first != nil {
		return "", first
	}
	return out, nil
}

// pyText writes a value as Jinja2 prints it: text as it is, True and False, None,
// whole numbers plainly, decimals as Python writes floats, and lists and objects as
// Python writes them.
func pyText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(t, ten)
	case int:
		return strconv.Itoa(t)
	case float64:
		return pyFloat(t)
	}
	return pyRepr(v)
}

// pyFloat is Python's repr of a float: the shortest text that reads back the same,
// with ".0" on whole numbers and an exponent outside 1e-4 to 1e16.
func pyFloat(f float64) string {
	switch {
	case math.IsInf(f, one):
		return "inf"
	case math.IsInf(f, -one):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	abs := math.Abs(f)
	if abs != float64(zero) && (abs < math.Pow10(-(two*two)) || abs >= math.Pow10(ten+five+one)) {
		s := strconv.FormatFloat(f, 'e', -one, float64Bits)
		mant, exp, _ := strings.Cut(s, "e")
		sign := exp[:one]
		digits := strings.TrimLeft(exp[one:], "0")
		if len(digits) < two {
			digits = strings.Repeat("0", two-len(digits)) + digits
		}
		return mant + "e" + sign + digits
	}
	s := strconv.FormatFloat(f, 'f', -one, float64Bits)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// pyRepr is Python's repr of a list or object of plain values.
func pyRepr(v any) string {
	switch t := v.(type) {
	case string:
		return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`, "\n", `\n`).Replace(t) + "'"
	case []any:
		parts := make([]string, zero, len(t))
		for _, e := range t {
			parts = append(parts, pyRepr(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		var keys []string
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, zero, len(keys))
		for _, k := range keys {
			parts = append(parts, pyRepr(k)+": "+pyRepr(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return pyText(v)
}

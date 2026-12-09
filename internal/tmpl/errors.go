package tmpl

import (
	"strconv"
	"strings"
)

// ErrorKind says what stopped a template.
type ErrorKind int

const (
	// KindSyntax is a tag or expression the engine can't read.
	KindSyntax ErrorKind = iota + 1
	// KindRefused is something the language leaves out on purpose: macros, includes,
	// extends, call blocks, filters and tests not on the list, and the like.
	KindRefused
	// KindUndefined is a name that nothing defines, used where a value is needed.
	KindUndefined
	// KindRuntime is any other failure while rendering, such as adding text to a number.
	KindRuntime
)

func (k ErrorKind) String() string {
	switch k {
	case KindSyntax:
		return "syntax"
	case KindRefused:
		return "refused"
	case KindUndefined:
		return "undefined"
	case KindRuntime:
		return "runtime"
	}
	return "error"
}

// Error is one problem in a template, with where it is.
type Error struct {
	Kind     ErrorKind
	Template string // the template's name, as given to Parse
	Pos      Pos    // where the problem is
	Tag      string // the tag, filter, test or method involved, when there is one
	Name     string // for KindUndefined, the name or dotted path that isn't defined
	Context  string // the opening words of the paragraph (segment) where it is
	Msg      string // plain sentence, without the template and place
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("template ")
	b.WriteString(strconv.Quote(e.Template))
	b.WriteString(", line ")
	b.WriteString(strconv.Itoa(e.Pos.Line))
	if e.Context != "" {
		b.WriteString(", in the paragraph starting ")
		b.WriteString(strconv.Quote(e.Context))
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

// ErrorList is every problem Parse found, in source order.
type ErrorList []*Error

func (l ErrorList) Error() string {
	parts := make([]string, len(l))
	for i, e := range l {
		parts[i] = e.Error()
	}
	return strings.Join(parts, "\n")
}

// newError builds an error at a source offset.
func (t *Template) newError(kind ErrorKind, off int, tag, msg string) *Error {
	p := t.position(off)
	return &Error{Kind: kind, Template: t.Name, Pos: p, Tag: tag, Msg: msg, Context: t.openingWords(p.Seg)}
}

// contextWords is how many words of a paragraph an error quotes.
const contextWords = eight

// openingWords is the first few words of a segment, as written in the template.
func (t *Template) openingWords(seg int) string {
	if seg < zero || seg >= len(t.segs) {
		return ""
	}
	// Read only as far as the words needed, so errors on a long paragraph stay quick.
	var f []string
	s := t.segs[seg]
	for len(s) > zero && len(f) <= contextWords {
		s = strings.TrimLeftFunc(s, pyIsSpace)
		if s == "" {
			break
		}
		end := strings.IndexFunc(s, pyIsSpace)
		if end < zero {
			end = len(s)
		}
		f = append(f, s[:end])
		s = s[end:]
	}
	if len(f) > contextWords {
		return strings.Join(f[:contextWords], " ") + " ..."
	}
	return strings.Join(f, " ")
}

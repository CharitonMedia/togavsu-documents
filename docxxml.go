package documents

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A small reader for the XML of a DOCX part, enough for the renderer in docxtmpl.go: it
// finds every tag with its place and name and pairs each opening tag with its closing
// tag. It never rewrites what it reads; the renderer cuts and joins the part's own
// bytes, so whatever the renderer doesn't touch stays exactly as Word wrote it.

var errNotWellFormed = errors.New("the file is not a DOCX Word can open: one of its parts isn't well-formed XML")

const (
	tagOpen  = 'o'
	tagClose = 'c'
	tagSelf  = 's'
)

// xtag is one tag in a part.
type xtag struct {
	start, end int
	name       string
	kind       byte
	// match is the index of the closing tag for an opening tag, the opening tag for a
	// closing tag, and the tag itself for a self-closing one.
	match int
}

// scanTags lists every tag in x, skipping comments, processing instructions, CDATA and
// the doctype. Quoted attribute values may hold > and are read whole.
func scanTags(x string) ([]xtag, error) {
	var out []xtag
	var stack []int
	i := zero
	for {
		lt := strings.IndexByte(x[i:], '<')
		if lt < zero {
			break
		}
		lt += i
		rest := x[lt:]
		skipTo := ""
		switch {
		case strings.HasPrefix(rest, "<!--"):
			skipTo = "-->"
		case strings.HasPrefix(rest, "<?"):
			skipTo = "?>"
		case strings.HasPrefix(rest, "<![CDATA["):
			skipTo = "]]>"
		case strings.HasPrefix(rest, "<!"):
			skipTo = ">"
		}
		if skipTo != "" {
			e := strings.Index(rest, skipTo)
			if e < zero {
				return nil, errNotWellFormed
			}
			i = lt + e + len(skipTo)
			continue
		}
		// Find the end of the tag, reading quoted values whole.
		j := lt + one
		var quote byte
		inQuote := false
		for ; j < len(x); j++ {
			c := x[j]
			if inQuote {
				if c == quote {
					inQuote = false
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote, inQuote = c, true
				continue
			}
			if c == '>' {
				break
			}
		}
		if j >= len(x) {
			return nil, errNotWellFormed
		}
		end := j + one
		body := x[lt+one : j]
		kind := byte(tagOpen)
		if strings.HasPrefix(body, "/") {
			kind = tagClose
			body = body[one:]
		} else if strings.HasSuffix(body, "/") {
			kind = tagSelf
			body = body[:len(body)-one]
		}
		name := body
		if k := strings.IndexAny(name, " \t\r\n"); k >= zero {
			name = name[:k]
		}
		idx := len(out)
		t := xtag{start: lt, end: end, name: name, kind: kind, match: idx}
		switch kind {
		case tagOpen:
			stack = append(stack, idx)
		case tagClose:
			if len(stack) == zero || out[stack[len(stack)-one]].name != name {
				return nil, errNotWellFormed
			}
			open := stack[len(stack)-one]
			stack = stack[:len(stack)-one]
			out[open].match = idx
			t.match = open
		}
		out = append(out, t)
		i = end
	}
	if len(stack) != zero {
		return nil, errNotWellFormed
	}
	return out, nil
}

// elemEnd is where the element that starts at tag i ends.
func elemEnd(tags []xtag, i int) int {
	return tags[tags[i].match].end
}

// attr reads one attribute of a tag, or "".
func attr(tag, name string) string {
	k := strings.Index(tag, " "+name+"=")
	if k < zero {
		return ""
	}
	v := tag[k+len(name)+two:]
	if v == "" {
		return ""
	}
	q := v[0]
	if q != '"' && q != '\'' {
		return ""
	}
	e := strings.IndexByte(v[one:], q)
	if e < zero {
		return ""
	}
	return v[one : e+one]
}

// unescapeXML decodes the character references in the text of a w:t element. For each
// byte of the decoded text, at[i] and to[i] are the bytes of raw that wrote it, so kept
// text can be copied back exactly as it was written.
func unescapeXML(raw string) (text string, at, to []int) {
	var b strings.Builder
	for i := zero; i < len(raw); {
		c := raw[i]
		if c == '&' {
			if e := strings.IndexByte(raw[i:], ';'); e > zero {
				ent := raw[i+one : i+e]
				if s, ok := decodeEntity(ent); ok {
					for k := zero; k < len(s); k++ {
						at = append(at, i)
						to = append(to, i+e+one)
					}
					b.WriteString(s)
					i += e + one
					continue
				}
			}
		}
		at = append(at, i)
		to = append(to, i+one)
		b.WriteByte(c)
		i++
	}
	return b.String(), at, to
}

func decodeEntity(ent string) (string, bool) {
	switch ent {
	case "amp":
		return "&", true
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "quot":
		return `"`, true
	case "apos":
		return "'", true
	}
	if strings.HasPrefix(ent, "#") {
		base := ten
		digits := ent[one:]
		if strings.HasPrefix(digits, "x") || strings.HasPrefix(digits, "X") {
			base = two * two * two * two
			digits = digits[one:]
		}
		n, err := strconv.ParseInt(digits, base, float64Bits)
		if err != nil || n < int64(zero) || n > utf8.MaxRune {
			return "", false
		}
		return string(rune(n)), true
	}
	return "", false
}

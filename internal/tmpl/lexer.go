package tmpl

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The lexer follows Jinja2 3.1.2's lexer with DocForge's settings: trim_blocks,
// lstrip_blocks and keep_trailing_newline on, the default delimiters, and "\n" as the
// newline sequence. Offsets are byte offsets in the normalized source (every "\r\n" and
// "\r" already turned into "\n", as Jinja2 does before it reads anything).

type tokKind int

const (
	tEOF tokKind = iota
	tData
	tVarBegin
	tVarEnd
	tBlockBegin
	tBlockEnd
	tName
	tString
	tInt
	tFloat
	tOp
	tSlot // {{slot:name}} when Options.Slots is on; val is the slot name
)

func (k tokKind) String() string {
	switch k {
	case tEOF:
		return "end of template"
	case tData:
		return "text"
	case tVarBegin:
		return "{{"
	case tVarEnd:
		return "}}"
	case tBlockBegin:
		return "{%"
	case tBlockEnd:
		return "%}"
	case tName:
		return "name"
	case tString:
		return "string"
	case tInt:
		return "integer"
	case tFloat:
		return "number"
	case tOp:
		return "operator"
	case tSlot:
		return "slot"
	}
	return "token"
}

type token struct {
	kind tokKind
	val  string // text for data, names, operators; decoded text for strings
	ival int64
	fval float64
	pos  int // start offset
	end  int // end offset (exclusive)
}

// tagSpan is one {{ }}, {% %} or {# #} in the source, used to classify segments.
type tagSpan struct {
	kind       byte // 'v', 'b' or 'c'
	start, end int
}

type lexer struct {
	src     string
	toks    []token
	spans   []tagSpan
	errs    []*Error
	slots   bool
	lineSt  bool // Jinja2's line_starting
	failure bool // a fatal lexing error stopped the scan
	t       *Template
}

// pyIsSpace reports whether r is whitespace for Python's str.isspace and the regex \s.
func pyIsSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\v', '\f', '\x1c', '\x1d', '\x1e', '\x1f', '\u0085':
		return true
	}
	if r < utf8.RuneSelf {
		return false
	}
	return unicode.IsSpace(r) || unicode.Is(unicode.Zs, r) || r == '\u2028' || r == '\u2029'
}

func pyRstrip(s string) string {
	return strings.TrimRightFunc(s, pyIsSpace)
}

// spanLen returns the length of the run of whitespace at s[i:].
func spaceRun(s string, i int) int {
	j := i
	for j < len(s) {
		r, n := utf8.DecodeRuneInString(s[j:])
		if !pyIsSpace(r) {
			break
		}
		j += n
	}
	return j - i
}

func allSpace(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !pyIsSpace(r) {
			return false
		}
	}
	return true
}

func (lx *lexer) fail(pos int, tag, msg string) {
	lx.errs = append(lx.errs, lx.t.newError(KindSyntax, pos, tag, msg))
}

func (lx *lexer) emit(t token) { lx.toks = append(lx.toks, t) }

// nextDelim finds the next "{{", "{%" or "{#" at or after pos.
func nextDelim(s string, pos int) int {
	for {
		i := strings.IndexByte(s[pos:], '{')
		if i < zero {
			return -1
		}
		i += pos
		if i+1 < len(s) && (s[i+1] == '{' || s[i+1] == '%' || s[i+1] == '#') {
			return i
		}
		pos = i + 1
	}
}

func (lx *lexer) run() {
	s := lx.src
	pos := zero
	lx.lineSt = true
	for pos < len(s) && !lx.failure {
		idx := nextDelim(s, pos)
		if idx < zero {
			lx.emit(token{kind: tData, val: s[pos:], pos: pos, end: len(s)})
			pos = len(s)
			break
		}
		text := s[pos:idx]
		kind := s[idx+1]
		sign := ""
		if idx+2 < len(s) && (s[idx+2] == '-' || s[idx+2] == '+') {
			sign = s[idx+2 : idx+3]
		}
		switch {
		case sign == "-":
			text = pyRstrip(text)
		case sign != "+" && kind != '{':
			lpos := strings.LastIndexByte(text, '\n') + 1
			if lpos > zero || lx.lineSt {
				if allSpace(text[lpos:]) {
					text = text[:lpos]
				}
			}
		}
		if text != "" {
			lx.emit(token{kind: tData, val: text, pos: pos, end: pos + len(text)})
		}
		lx.lineSt = false
		start := idx
		pos = idx + 2 + len(sign)
		switch kind {
		case '#':
			pos = lx.comment(start, pos)
		case '%':
			pos = lx.tag(start, pos, false)
		case '{':
			if lx.slots {
				if name, end, ok := slotAt(s, idx); ok {
					lx.emit(token{kind: tSlot, val: name, pos: idx, end: end})
					lx.spans = append(lx.spans, tagSpan{'v', idx, end})
					pos = end
					continue
				}
			}
			pos = lx.tag(start, pos, true)
		}
	}
	lx.emit(token{kind: tEOF, pos: len(s), end: len(s)})
}

// slotAt matches {{ slot:name }} at i: lower-case letters, digits and underscores.
func slotAt(s string, i int) (string, int, bool) {
	j := i + 2
	j += spaceRun(s, j)
	if !strings.HasPrefix(s[j:], "slot:") {
		return "", 0, false
	}
	j += five
	k := j
	for k < len(s) && (s[k] >= 'a' && s[k] <= 'z' || s[k] >= '0' && s[k] <= '9' || s[k] == '_') {
		k++
	}
	if k == j {
		return "", 0, false
	}
	name := s[j:k]
	k += spaceRun(s, k)
	if !strings.HasPrefix(s[k:], "}}") {
		return "", 0, false
	}
	return name, k + 2, true
}

// comment skips a comment whose body starts at pos and returns the position after it.
func (lx *lexer) comment(start, pos int) int {
	s := lx.src
	for p := pos; p < len(s); p++ {
		switch {
		case strings.HasPrefix(s[p:], "+#}"):
			end := p + 3
			lx.spans = append(lx.spans, tagSpan{'c', start, end})
			lx.lineSt = false
			return end
		case strings.HasPrefix(s[p:], "-#}"):
			end := p + 3
			end += spaceRun(s, end)
			lx.spans = append(lx.spans, tagSpan{'c', start, end})
			lx.lineSt = s[end-1] == '\n'
			return end
		case strings.HasPrefix(s[p:], "#}"):
			end := p + 2
			if end < len(s) && s[end] == '\n' {
				end++
			}
			lx.spans = append(lx.spans, tagSpan{'c', start, end})
			lx.lineSt = s[end-1] == '\n'
			return end
		}
	}
	lx.fail(start, "comment", "a comment is missing its closing #}")
	lx.failure = true
	return len(s)
}

// tag lexes a {{ }} or {% %} tag whose contents start at pos.
func (lx *lexer) tag(start, pos int, isVar bool) int {
	s := lx.src
	if isVar {
		lx.emit(token{kind: tVarBegin, pos: start, end: pos})
	} else {
		lx.emit(token{kind: tBlockBegin, pos: start, end: pos})
	}
	var balance []byte
	for pos < len(s) {
		if len(balance) == 0 {
			if end, ok := tagEnd(s, pos, isVar); ok {
				if isVar {
					lx.emit(token{kind: tVarEnd, pos: pos, end: end})
				} else {
					lx.emit(token{kind: tBlockEnd, pos: pos, end: end})
				}
				lx.spans = append(lx.spans, tagSpan{map[bool]byte{true: 'v', false: 'b'}[isVar], start, end})
				lx.lineSt = s[end-1] == '\n'
				return end
			}
		}
		if n := spaceRun(s, pos); n > zero {
			pos += n
			continue
		}
		if n := matchFloat(s, pos); n > zero {
			txt := strings.ReplaceAll(s[pos:pos+n], "_", "")
			f, err := strconv.ParseFloat(txt, 64)
			if err != nil && !isRangeErr(err) {
				lx.fail(pos, "", "this number can't be read: "+s[pos:pos+n])
			}
			lx.emit(token{kind: tFloat, fval: f, val: s[pos : pos+n], pos: pos, end: pos + n})
			pos += n
			continue
		}
		if n := matchInt(s, pos); n > zero {
			txt := strings.ReplaceAll(s[pos:pos+n], "_", "")
			v, err := strconv.ParseInt(txt, 0, 64)
			if err != nil {
				lx.fail(pos, "", "this number is too large: "+s[pos:pos+n])
			}
			lx.emit(token{kind: tInt, ival: v, val: s[pos : pos+n], pos: pos, end: pos + n})
			pos += n
			continue
		}
		if n := matchName(s, pos); n > zero {
			lx.emit(token{kind: tName, val: s[pos : pos+n], pos: pos, end: pos + n})
			pos += n
			continue
		}
		if s[pos] == '\'' || s[pos] == '"' {
			if n := matchString(s, pos); n > zero {
				body := s[pos+1 : pos+n-1]
				val, err := unescapePy(body)
				if err != "" {
					lx.fail(pos, "", err)
				}
				lx.emit(token{kind: tString, val: val, pos: pos, end: pos + n})
				pos += n
				continue
			}
		}
		if op := matchOp(s, pos); op != "" {
			switch op {
			case "{":
				balance = append(balance, '}')
			case "(":
				balance = append(balance, ')')
			case "[":
				balance = append(balance, ']')
			case "}", ")", "]":
				if len(balance) == 0 {
					lx.fail(pos, "", "unexpected '"+op+"'")
					return lx.recover(start, pos+1, isVar)
				}
				want := balance[len(balance)-1]
				balance = balance[:len(balance)-1]
				if want != op[0] {
					lx.fail(pos, "", "unexpected '"+op+"', expected '"+string(want)+"'")
					return lx.recover(start, pos+1, isVar)
				}
			}
			lx.emit(token{kind: tOp, val: op, pos: pos, end: pos + len(op)})
			pos += len(op)
			continue
		}
		r, _ := utf8.DecodeRuneInString(s[pos:])
		lx.fail(pos, "", "unexpected character "+strconv.QuoteRune(r))
		return lx.recover(start, pos+1, isVar)
	}
	if isVar {
		lx.fail(start, "", "a {{ is missing its closing }}")
	} else {
		lx.fail(start, "", "a {% is missing its closing %}")
	}
	lx.failure = true
	return len(s)
}

// recover skips to the end of a broken tag, drops the tag's tokens, and goes on.
func (lx *lexer) recover(start, pos int, isVar bool) int {
	s := lx.src
	// Drop the tokens of this tag, so the parser never sees half of it.
	for len(lx.toks) > 0 && lx.toks[len(lx.toks)-1].pos >= start {
		lx.toks = lx.toks[:len(lx.toks)-1]
	}
	closer := "%}"
	if isVar {
		closer = "}}"
	}
	i := strings.Index(s[pos:], closer)
	if i < zero {
		lx.failure = true
		return len(s)
	}
	end := pos + i + 2
	lx.spans = append(lx.spans, tagSpan{map[bool]byte{true: 'v', false: 'b'}[isVar], start, end})
	lx.lineSt = false
	return end
}

func isRangeErr(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

// tagEnd matches a tag's closing delimiter at pos.
func tagEnd(s string, pos int, isVar bool) (int, bool) {
	if isVar {
		if strings.HasPrefix(s[pos:], "-}}") {
			end := pos + 3
			return end + spaceRun(s, end), true
		}
		if strings.HasPrefix(s[pos:], "}}") {
			return pos + 2, true
		}
		return 0, false
	}
	if strings.HasPrefix(s[pos:], "+%}") {
		return pos + 3, true
	}
	if strings.HasPrefix(s[pos:], "-%}") {
		end := pos + 3
		return end + spaceRun(s, end), true
	}
	if strings.HasPrefix(s[pos:], "%}") {
		end := pos + 2
		if end < len(s) && s[end] == '\n' { // trim_blocks
			end++
		}
		return end, true
	}
	return 0, false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digits matches (\d+_)*\d+ at i and returns its length.
func digits(s string, i int) int {
	j := i
	for {
		k := j
		for k < len(s) && isDigit(s[k]) {
			k++
		}
		if k == j {
			return j - i
		}
		j = k
		if j < len(s) && s[j] == '_' && j+1 < len(s) && isDigit(s[j+1]) {
			j++
			continue
		}
		return j - i
	}
}

// matchFloat matches Jinja2's float_re at i.
func matchFloat(s string, i int) int {
	if i > zero && s[i-1] == '.' {
		return zero
	}
	n := digits(s, i)
	if n == zero {
		return zero
	}
	j := i + n
	exp := func(k int) int {
		if k < len(s) && (s[k] == 'e' || s[k] == 'E') {
			m := k + 1
			if m < len(s) && (s[m] == '+' || s[m] == '-') {
				m++
			}
			if d := digits(s, m); d > zero {
				return m + d - k
			}
		}
		return zero
	}
	if j < len(s) && s[j] == '.' {
		if d := digits(s, j+1); d > zero {
			k := j + 1 + d
			return k + exp(k) - i
		}
	}
	if e := exp(j); e > zero {
		return j + e - i
	}
	return zero
}

// matchInt matches Jinja2's integer_re at i.
func matchInt(s string, i int) int {
	if i >= len(s) || !isDigit(s[i]) {
		return zero
	}
	if s[i] == '0' && i+1 < len(s) {
		var ok func(byte) bool
		switch s[i+1] {
		case 'b', 'B':
			ok = func(c byte) bool { return c == '0' || c == '1' }
		case 'o', 'O':
			ok = func(c byte) bool { return c >= '0' && c <= '7' }
		case 'x', 'X':
			ok = func(c byte) bool {
				return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
			}
		}
		if ok != nil {
			j := i + 2
			for {
				k := j
				if k < len(s) && s[k] == '_' {
					k++
				}
				if k < len(s) && ok(s[k]) {
					j = k + 1
					continue
				}
				break
			}
			if j > i+2 {
				return j - i
			}
		}
	}
	if s[i] == '0' {
		j := i + 1
		for {
			k := j
			if k < len(s) && s[k] == '_' {
				k++
			}
			if k < len(s) && s[k] == '0' {
				j = k + 1
				continue
			}
			return j - i
		}
	}
	return digits(s, i)
}

func matchName(s string, i int) int {
	j := i
	for j < len(s) {
		r, n := utf8.DecodeRuneInString(s[j:])
		if r == '_' || unicode.IsLetter(r) || (j > i && (unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Nd, r) || unicode.Is(unicode.Pc, r))) {
			j += n
			continue
		}
		break
	}
	return j - i
}

// matchString matches a quoted string at i, backslash escapes included.
func matchString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j + 1 - i
		}
	}
	return zero
}

var operators = []string{"//", "**", "==", "!=", ">=", "<=", "+", "-", "/", "*", "%", "~", "[", "]", "(", ")", "{", "}", ">", "<", "=", ".", ":", "|", ",", ";"}

func matchOp(s string, i int) string {
	for _, op := range operators {
		if strings.HasPrefix(s[i:], op) {
			return op
		}
	}
	return ""
}

// unescapePy decodes Python's unicode-escape sequences, as Jinja2 does for string
// literals. It returns an error message for a bad escape.
func unescapePy(s string) (string, string) {
	if !strings.Contains(s, "\\") {
		return s, ""
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			if c == '\\' {
				return "", "a string ends with a lone backslash"
			}
			b.WriteByte(c)
			continue
		}
		i++
		switch e := s[i]; e {
		case '\n':
		case '\\':
			b.WriteByte('\\')
		case '\'':
			b.WriteByte('\'')
		case '"':
			b.WriteByte('"')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'x', 'u', 'U':
			n := map[byte]int{'x': two, 'u': four, 'U': eight}[e]
			if i+1+n > len(s) {
				return "", "a string has a truncated \\" + string(e) + " escape"
			}
			v, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
			if err != nil {
				return "", "a string has a truncated \\" + string(e) + " escape"
			}
			if v > unicode.MaxRune {
				return "", "a string has an escape outside Unicode"
			}
			b.WriteRune(rune(v))
			i += n
		case 'N':
			return "", "named escapes such as \\N{...} aren't supported"
		default:
			if e >= '0' && e <= '7' {
				v := int(e - '0')
				k := one
				for k < three && i+k < len(s) && s[i+k] >= '0' && s[i+k] <= '7' {
					v = v*8 + int(s[i+k]-'0')
					k++
				}
				b.WriteRune(rune(v))
				i += k - 1
				continue
			}
			b.WriteByte('\\')
			b.WriteByte(e)
		}
	}
	return b.String(), ""
}

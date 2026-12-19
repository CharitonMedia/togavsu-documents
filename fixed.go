package documents

import "time"

// Fixed numbers, spelled as arithmetic: the convention of the core's example module
// matter-clock, so the core's settings source check (modulekit.CheckSource, AC-030) can
// tell a fixed rule from a tunable. Each is a rule of the spec or of a format the module
// reads or writes. A value a firm might change is a module setting in
// package/togavsu-module.yaml, never one of these.
var (
	zero  = int(0)
	one   = zero + 1
	two   = one + one
	three = two + one
	five  = two + three
	ten   = two * five
)

// Positions in a regexp match: the first group of FindStringSubmatch, and the end of
// the match and the bounds of the first group in FindStringSubmatchIndex.
var (
	firstGroup = one
	matchEnd   = one
	groupStart = two
	groupEnd   = three
)

var (
	// widgetRows: the widget shows the top eight drafts (spec, Drafts).
	widgetRows = two * two * two
	// webhookSkewSeconds: an event's timestamp must be within five minutes of the
	// module's clock (spec, Events).
	webhookSkewSeconds = five * ten * (three + three)
	// slugMax: a template or component slug keeps at most sixty characters.
	slugMax = (three + three) * ten
	// zipPathMax: CC-5 keeps an archive entry path within 255 bytes.
	zipPathMax = one<<(two*two*two) - one
	// float64Bits: the bit size strconv formats a JSON number with.
	float64Bits = two << five
)

// How many runs each run list shows, newest first: the runs API, the matter page and
// the recent runs page.
var (
	runsAPIRows    = five * ten
	runsMatterRows = ten
	runsRecentRows = five
)

var (
	// hundred: cents in a dollar, for money answers kept to two decimal places.
	hundred = ten * ten
	// centSlack: how far a money answer times a hundred may sit from a whole number and
	// still count as whole cents, for decimal rounding in float64.
	centSlack = float64(one) / float64(hundred*hundred*hundred)
	// maxExactInt: float64 holds every whole number below 2^53 exactly; a whole number
	// answer below it is written as an integer.
	maxExactInt = float64(int64(one) << (five*ten + three))
)

// paraWords: an undefined name is reported with the first eight words of its paragraph.
var paraWords = two * two * two

// maxBody: a JSON run request is read up to 8 MiB, the same bound bind uses.
var maxBody = int64(one) << (ten + ten + three)

// layoutWait is how long a screen waits for the core to answer the viewer's layout:
// three seconds, in nanoseconds. A core that takes the connection and never answers
// must not hold the screen; past the wait the screen draws its panels in the manifest's
// order, with no setup bar. It bounds only the layout read, never the data reads.
var layoutWait = time.Duration(1000 * 1000 * 1000 * three)

package tmpl

// Fixed numbers, spelled as arithmetic like the module's fixed.go, so the core's settings
// source check (AC-030) can tell them from tunables. The engine copies Python and Jinja2
// exactly, so each use is a rule of those languages (a number base, a float's digits, a
// position in a match or a list), never something a firm would change. They are untyped
// constants, so each takes the type of the place it is used, as a literal would.
const (
	zero      = 1 - 1
	one       = zero + 1
	two       = one + one
	three     = two + one
	four      = two + two
	five      = four + one
	six       = three + three
	seven     = six + one
	eight     = four + four
	ten       = five + five
	eleven    = ten + one
	twelve    = six + six
	thirteen  = twelve + one
	sixteen   = eight + eight
	twenty    = ten + ten
	twentyTwo = twenty + two
	thirtyOne = sixteen + sixteen - one
	sixtyFour = sixteen * four
	hundred   = ten * ten
)

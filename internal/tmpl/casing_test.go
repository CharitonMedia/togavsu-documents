package tmpl

import "testing"

// TestFullCaseMappings checks the cases where Python maps one character to several,
// and the Greek final sigma, against what Python 3 and Jinja2 give for the same calls.
func TestFullCaseMappings(t *testing.T) {
	src := "{{ s|upper }}|{{ s|lower }}|{{ s.title() }}|{{ s|capitalize }}|{{ s|title }}"
	cases := []struct{ in, want string }{
		{"ﬁ", "FI|ﬁ|Fi|Fi|FI"},
		{"İ", "İ|i̇|İ|İ|İ"},
		{"ΣΑΣ", "ΣΑΣ|σας|Σας|Σας|Σας"},
		{"ŉ", "ʼN|ŉ|ʼN|ʼN|ʼN"},
		{"ﬁne ﬂour", "FINE FLOUR|ﬁne ﬂour|Fine Flour|Fine ﬂour|FIne FLour"},
		{"ΟΔΟΣ ΚΑΙ ΣΑΣ.", "ΟΔΟΣ ΚΑΙ ΣΑΣ.|οδος και σας.|Οδος Και Σας.|Οδος και σας.|Οδος Και Σας."},
		{"A'Σ", "A'Σ|a'ς|A'Σ|A'ς|A'σ"},
		{"Σ", "Σ|σ|Σ|Σ|Σ"},
		{"aΣb", "AΣB|aσb|Aσb|Aσb|Aσb"},
		{"ǅ", "Ǆ|ǆ|ǅ|ǅ|Ǆ"},
		{"ß straße", "SS STRASSE|ß straße|Ss Straße|Ss straße|SS Straße"},
	}
	for _, c := range cases {
		if got := render(t, src, map[string]any{"s": c.in}); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}

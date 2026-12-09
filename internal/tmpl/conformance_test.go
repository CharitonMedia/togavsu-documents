package tmpl

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConformance is MOD-TPL-01 (PRD 12.8): every synthetic template in
// testdata/conformance/cases must render byte for byte as Jinja2 3.1.2 rendered it with
// DocForge's environment and filters (testdata/conformance/render.py made the expected
// files). A case whose expected file is NAME.err must fail with an error of the matching
// kind instead.
func TestConformance(t *testing.T) {
	dir := filepath.Join("testdata", "conformance")
	shared := loadContext(t, filepath.Join(dir, "context.json"))
	cases, err := filepath.Glob(filepath.Join(dir, "cases", "*.j2"))
	if err != nil || len(cases) == 0 {
		t.Fatalf("no conformance cases found: %v", err)
	}
	for _, path := range cases {
		name := strings.TrimSuffix(filepath.Base(path), ".j2")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			ctx := shared
			if own := filepath.Join(dir, "cases", name+".json"); fileExists(own) {
				ctx = loadContext(t, own)
			}
			outPath := filepath.Join(dir, "expected", name+".out")
			errPath := filepath.Join(dir, "expected", name+".err")
			tpl, perr := Parse(name+".j2", string(src))
			var got string
			rerr := perr
			if perr == nil {
				got, rerr = tpl.Render(ctx)
			}
			switch {
			case fileExists(outPath):
				want, err := os.ReadFile(outPath)
				if err != nil {
					t.Fatal(err)
				}
				if rerr != nil {
					t.Fatalf("Jinja2 rendered this case, the engine failed: %v", rerr)
				}
				if got != string(want) {
					t.Errorf("output differs from Jinja2\n got: %q\nwant: %q\n%s", got, want, firstDiff(got, string(want)))
				}
			case fileExists(errPath):
				raw, err := os.ReadFile(errPath)
				if err != nil {
					t.Fatal(err)
				}
				class := strings.TrimSpace(string(raw))
				if rerr == nil {
					t.Fatalf("Jinja2 raised %s, the engine rendered %q", class, got)
				}
				var te *Error
				if !errors.As(rerr, &te) {
					t.Fatalf("error is %T, want *Error: %v", rerr, rerr)
				}
				want := KindRuntime
				if class == "UndefinedError" {
					want = KindUndefined
				}
				if te.Kind != want {
					t.Errorf("Jinja2 raised %s, the engine's error kind is %v: %v", class, te.Kind, rerr)
				}
				if te.Template != name+".j2" || te.Pos.Line == 0 {
					t.Errorf("error does not name the template and line: %v", rerr)
				}
			default:
				t.Fatalf("no expected output for %s; run render.py", name)
			}
		})
	}
}

func loadContext(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := FromJSON(data)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	d, ok := v.(*Dict)
	if !ok {
		t.Fatalf("%s: top level is not an object", path)
	}
	out := map[string]any{}
	for _, k := range d.Keys() {
		out[k], _ = d.Get(k)
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func firstDiff(got, want string) string {
	n := len(got)
	if len(want) < n {
		n = len(want)
	}
	i := 0
	for i < n && got[i] == want[i] {
		i++
	}
	lo := i - 40
	if lo < 0 {
		lo = 0
	}
	hg, hw := i+40, i+40
	if hg > len(got) {
		hg = len(got)
	}
	if hw > len(want) {
		hw = len(want)
	}
	return "first difference at byte " + itoa(int64(i)) + "\n got: ..." + strconvQ(got[lo:hg]) + "\nwant: ..." + strconvQ(want[lo:hw])
}

func strconvQ(s string) string { return pyStrRepr(s) }

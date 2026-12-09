package documents

import (
	"regexp"
	"strings"
)

// Which names a template uses. The assemble page asks for every used name that isn't a
// known value or a question (PRD 12.6), as 1.x does for manual tokens. Today the names
// come from a scan of {{ name }} expressions and {% for %} blocks; the template
// engine's parser replaces this scan through the same interface, by setting usedNames.

// nameSource lists the names a template body uses, in order of first use, each once.
// A name is a root value (client_full_name, matter, parties_by_role), or answers.<name>
// for a question's answer. Slots are not names.
type nameSource interface {
	UsedNames(d *docx) []string
}

// usedNames is the scan the module uses now.
var usedNames nameSource = exprScan{}

// exprRe matches an output expression that names a value: a root name (1.x tokens
// included, with the 1.x token form name:attr) and any dotted attributes or [index]
// steps after it.
var exprRe = regexp.MustCompile(`\{\{-?\s*([a-z0-9_]+(?::[a-z0-9_]+)?(?:\.[a-z0-9_]+|\[-?[0-9]+\])*)\s*-?\}\}`)

// forRe matches a paragraph that is only a for block's opening tag.
var forRe = regexp.MustCompile(`^\s*\{%-?\s*for\s+([a-z_][a-z0-9_]*)\s+in\s+([a-z0-9_]+(?:\.[a-z0-9_]+|\[-?[0-9]+\])*)\s*-?%\}\s*$`)

// endforRe matches a paragraph that is only a for block's closing tag.
var endforRe = regexp.MustCompile(`^\s*\{%-?\s*endfor\s*-?%\}\s*$`)

// tagRe finds any block tag, to refuse the ones this scan doesn't render.
var tagRe = regexp.MustCompile(`\{%-?\s*([a-z_]+)`)

type exprScan struct{}

// UsedNames scans every text part. A name bound by a for block, and loop, are not
// names the template asks for.
func (exprScan) UsedNames(d *docx) []string {
	seen := map[string]bool{}
	bound := map[string]bool{"loop": true}
	var out []string
	add := func(path string) {
		root, rest := splitRoot(path)
		if root == "" || strings.HasPrefix(root, "slot:") || bound[root] {
			return
		}
		name := root
		if root == valAnswers {
			if attr, _ := splitRoot(strings.TrimPrefix(rest, ".")); strings.HasPrefix(rest, ".") && attr != "" {
				name = valAnswers + "." + attr
			}
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, n := range d.textParts() {
		x := string(d.parts[n])
		for _, para := range paragraphTexts(x) {
			if m := forRe.FindStringSubmatch(para); m != nil {
				bound[m[firstGroup]] = true
				add(m[firstGroup+one])
				continue
			}
			for _, m := range exprRe.FindAllStringSubmatch(para, -1) {
				add(m[firstGroup])
			}
		}
	}
	return out
}

// splitRoot splits a path into its root name and the steps after it.
func splitRoot(path string) (string, string) {
	if i := strings.IndexAny(path, ".["); i != -1 {
		return path[:i], path[i:]
	}
	return path, ""
}

// paragraphTexts is each paragraph's joined run text, in order.
func paragraphTexts(x string) []string {
	els := scanText(x)
	order, groups := paragraphs(x, els)
	var out []string
	for _, p := range order {
		var sb strings.Builder
		for _, i := range groups[p] {
			sb.WriteString(x[els[i].cstart:els[i].cend])
		}
		out = append(out, sb.String())
	}
	return out
}

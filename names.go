package documents

import (
	"regexp"
	"strings"
)

// Which names a template uses. The assemble page asks for every used name that isn't a
// known value or a question (PRD 12.6), as 1.x does for manual tokens. The names come
// from the template engine's own reading of each part; a 1.x template lists its 1.x
// tokens, and a template the engine can't read falls back to a scan of {{ name }}
// expressions and {% for %} blocks, so the page still shows what it can.

// nameSource lists the names a template body uses, in order of first use, each once.
// A name is a root value (client_full_name, matter, parties_by_role), or answers.<name>
// for a question's answer. Slots are not names.
type nameSource interface {
	UsedNames(d *docx) []string
}

// usedNames is the reading the module uses.
var usedNames nameSource = engineNames{}

// engineNames reads names with the template engine.
type engineNames struct{}

// UsedNames lists the outside names every text part reads, in order of first use. A
// name a template sets itself, a loop variable and loop are not asked for.
func (engineNames) UsedNames(d *docx) []string {
	if d.classic() {
		return d.tokens()
	}
	if problems, err := d.syntaxProblems(); err != nil || len(problems) > zero {
		return exprScan{}.UsedNames(d)
	}
	reps, err := d.report()
	if err != nil {
		return exprScan{}.UsedNames(d)
	}
	seen := map[string]bool{}
	var out []string
	for _, rep := range reps {
		for _, n := range rep.r.Names {
			name := n.Root
			if n.Root == valAnswers {
				if attr, _ := splitRoot(strings.TrimPrefix(n.Path, valAnswers+".")); strings.HasPrefix(n.Path, valAnswers+".") && attr != "" {
					name = valAnswers + "." + attr
				}
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out
}

// exprRe matches an output expression that names a value: a root name (1.x tokens
// included, with the 1.x token form name:attr) and any dotted attributes or [index]
// steps after it.
var exprRe = regexp.MustCompile(`\{\{-?\s*([a-z0-9_]+(?::[a-z0-9_]+)?(?:\.[a-z0-9_]+|\[-?[0-9]+\])*)\s*-?\}\}`)

// forRe matches a paragraph that is only a for block's opening tag.
var forRe = regexp.MustCompile(`^\s*\{%-?\s*for\s+([a-z_][a-z0-9_]*)\s+in\s+([a-z0-9_]+(?:\.[a-z0-9_]+|\[-?[0-9]+\])*)\s*-?%\}\s*$`)

// endforRe matches a paragraph that is only a for block's closing tag.
var endforRe = regexp.MustCompile(`^\s*\{%-?\s*endfor\s*-?%\}\s*$`)

// exprScan is the fallback scan for a template the engine can't read.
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

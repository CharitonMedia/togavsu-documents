package documents

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// renderRun checks the assemble form and fills every template of the run in memory. It
// is the part of a run that Generate and Test with matter share (PRD 12.7). With record
// set, a refused run is saved as a failed run naming each template and name, never a
// value; without it, nothing is saved and the refusal is only returned. It publishes
// nothing either way.
func (s *Server) renderRun(ctx context.Context, v viewer, matterID string, in generateInput, record bool) (*Run, []rendered, error) {
	run := &Run{ID: s.id(), MatterID: matterID, TemplateID: in.TemplateID, PackageID: in.PackageID, StartedAt: s.now(),
		ManualTokens: []string{}, ErrorReport: []Missing{}, FileIDs: []string{}, PDFFileIDs: []string{}}
	if in.runID != "" {
		run.ID = in.runID
	}
	a, items, res, err := s.assembly(ctx, v, matterID, in, false)
	if errors.Is(err, errChooseClient) {
		return nil, nil, unprocessable(errChooseClient.Error(), map[string]any{"code": "client_choice_required", "clients": a.Clients})
	}
	if err != nil {
		return nil, nil, err
	}
	run.principal = res.ClientID
	run.ErrorReport = append(run.ErrorReport, a.Refused...)
	// Every token: resolved, or typed by hand; a blank typed value is refused.
	values := map[string]string{}
	manual := map[string]bool{}
	for _, row := range a.Tokens {
		if !row.NeedsInput && row.Name != "document_title" {
			values[row.Name] = res.Values[row.Name].Value
			continue
		}
		if row.Name == "document_title" && strings.TrimSpace(in.DocumentTitle) == "" && len(items) > one {
			continue // each template's own name
		}
		if row.Name == "document_title" && !row.NeedsInput {
			values[row.Name] = res.Values[row.Name].Value
			continue
		}
		typed, ok := in.Values[row.Name]
		if !ok || strings.TrimSpace(typed) == "" {
			reason := "not filled"
			if ok {
				reason = "the typed value is blank"
			}
			for _, p := range items {
				for _, n := range p.Tokens {
					if n == row.Name {
						run.ErrorReport = append(run.ErrorReport, Missing{TemplateID: p.T.ID, TemplateName: p.T.Name, Token: n, Reason: reason})
					}
				}
			}
			continue
		}
		values[row.Name] = typed
		manual[row.Name] = true
	}
	for n := range manual {
		run.ManualTokens = append(run.ManualTokens, n)
	}
	sort.Strings(run.ManualTokens)
	// The questions' answers, checked against the questions. They live in memory for
	// this run only.
	ans := in.answers.read(a.Questions)
	run.ErrorReport = append(run.ErrorReport, checkAnswers(a.Questions, ans, a.owners)...)
	if len(run.ErrorReport) > 0 {
		return s.refuse(ctx, run, v, record)
	}

	vals, err := s.buildValues(ctx, v, res)
	if err != nil {
		return nil, nil, err
	}
	answers := answerValues(a.Questions, ans)
	for n, val := range values {
		if q, ok := strings.CutPrefix(n, valAnswers+"."); ok {
			answers[q] = val
			continue
		}
		vals[n] = val
	}
	vals[valAnswers] = answers

	var out []rendered
	for _, p := range items {
		title := strings.TrimSpace(in.DocumentTitle)
		if title == "" {
			title = p.T.Name
		}
		vals["document_title"] = title
		if err := renderDoc(p.Doc, vals); err != nil {
			var ue *undefinedError
			var se *syntaxError
			var re *renderError
			switch {
			case errors.As(err, &ue):
				run.ErrorReport = append(run.ErrorReport, Missing{TemplateID: p.T.ID, TemplateName: p.T.Name, Token: ue.Name,
					Reason: "undefined, in the paragraph starting \"" + ue.Para + "\""})
			case errors.As(err, &se):
				for _, pr := range se.Problems {
					run.ErrorReport = append(run.ErrorReport, Missing{TemplateID: p.T.ID, TemplateName: p.T.Name, Reason: pr.String()})
				}
			case errors.As(err, &re):
				run.ErrorReport = append(run.ErrorReport, Missing{TemplateID: p.T.ID, TemplateName: p.T.Name, Reason: re.Error()})
			case errors.Is(err, errNotWellFormed):
				run.ErrorReport = append(run.ErrorReport, Missing{TemplateID: p.T.ID, TemplateName: p.T.Name, Reason: err.Error()})
			default:
				return nil, nil, err
			}
			continue
		}
		b, err := p.Doc.bytes()
		if err != nil {
			if record {
				r, ferr := s.failRun(ctx, run, v, run.principal, p.T, "the draft could not be written", err)
				return r, nil, ferr
			}
			return nil, nil, err
		}
		out = append(out, rendered{p: p, name: s.arrivalName(p.T, res), body: b})
	}
	if len(run.ErrorReport) > 0 {
		return s.refuse(ctx, run, v, record)
	}
	return run, out, nil
}

// refuse ends a run whose form or templates didn't pass: saved as failed when record
// is set, and answered with every template and name it stopped on.
func (s *Server) refuse(ctx context.Context, run *Run, v viewer, record bool) (*Run, []rendered, error) {
	if record {
		if err := s.saveFailed(ctx, run, v, run.principal); err != nil {
			return nil, nil, err
		}
	}
	var parts []string
	for _, m := range run.ErrorReport {
		if m.Token != "" {
			parts = append(parts, m.TemplateName+": "+m.Token+" ("+m.Reason+")")
		} else {
			parts = append(parts, m.TemplateName+": "+m.Reason)
		}
	}
	err := unprocessable("Nothing was generated. "+strings.Join(parts, "; "), map[string]any{"missing": run.ErrorReport})
	if !record {
		return nil, nil, err
	}
	return run, nil, err
}

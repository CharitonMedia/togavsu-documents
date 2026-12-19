package documents

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/forms"
)

// Test with matter (PRD 12.7): staff pick a matter and answers, and the module fills
// the template into a preview DOCX that is returned to them and filed nowhere. Nothing
// is uploaded, no run is recorded and no event is written (MOD-TPL-12). It reads the
// matter as the viewer, so walls and firm-only rules apply as they do on Generate.

// testPage is the Test with matter page: first a matter to pick, then the same inputs
// as the assemble page, posting to the preview endpoint.
func (s *Server) testPage(w http.ResponseWriter, r *http.Request, v viewer) {
	ctx := r.Context()
	t, err := s.template(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	matterID := q.Get("matter_id")
	if matterID == "" {
		// The core's matter list takes no search, so the module narrows it here.
		all, err := listAll[coreMatter](ctx, s, "/api/v1/matters", nil, v.Token)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		ms := matchMatters(all, q.Get("q"))
		s.arrangedPage(w, r, v, "test-pick", "Test with matter: "+t.Name, nil, map[string]any{"T": t, "Q": q.Get("q"), "Matters": ms})
		return
	}
	m, err := s.getMatter(ctx, v.Token, matterID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := generateInput{TemplateID: t.ID, ClientContactID: q.Get("client_contact_id"), ServedPartyID: q.Get("served_party_id"),
		DocumentTitle: q.Get("document_title"), FilingDate: q.Get("filing_date")}
	a, _, _, err := s.assembly(ctx, v, m.ID, in, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	qh, repeating, err := questionsBlock(a.Questions)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.arrangedPage(w, r, v, "test", "Test with matter: "+t.Name, &m, map[string]any{"T": t, "A": a, "In": in, "Questions": qh,
		"Repeating": repeating})
}

// matchMatters keeps the matters whose number or name holds every word of the search,
// ignoring case. A blank search keeps them all.
func matchMatters(ms []coreMatter, search string) []coreMatter {
	words := strings.Fields(strings.ToLower(search))
	if len(words) == zero {
		return ms
	}
	out := []coreMatter{}
	for _, m := range ms {
		text := strings.ToLower(m.Number + " " + m.Name)
		keep := true
		for _, w := range words {
			if !strings.Contains(text, w) {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, m)
		}
	}
	return out
}

// previewAPI fills the template on the matter and answers the DOCX itself. A refusal
// names each name and reason, as Generate does, and nothing is saved either way.
func (s *Server) previewAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	in, err := readRun(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in.TemplateID, in.PackageID = r.PathValue("id"), ""
	if in.MatterID == "" {
		s.fail(w, r, unprocessable("pick a matter to test with", nil))
		return
	}
	_, out, err := s.renderRun(r.Context(), v, in.MatterID, in, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(out) != one {
		s.fail(w, r, unprocessable("the preview could not be made", nil))
		return
	}
	name := out[0].p.T.Slug + "-preview.docx"
	w.Header().Set("Content-Type", docxMedia)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(out[0].body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out[0].body)
}

// hasGroup reports whether any question is a repeating group, which needs the forms
// kit's Add and Remove script.
func hasGroup(qs []Question) bool {
	for _, q := range qs {
		if q.Type == qGroup {
			return true
		}
	}
	return false
}

// questionsBlock is what the assemble and test pages draw after the token inputs.
func questionsBlock(qs []Question) (template.HTML, bool, error) {
	h, err := questionsHTML(qs, forms.Answers{})
	return h, hasGroup(qs), err
}

// editorData is what the questions editor on the template and package pages draws.
func editorData(action, ret string, qs []Question, r *http.Request) map[string]any {
	return map[string]any{"Action": action, "Return": ret, "Rows": editorRows(qs), "Types": questionTypes, "Ops": conditionOps,
		"Context": contextToken(r)}
}

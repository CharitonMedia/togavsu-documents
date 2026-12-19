package acceptance

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	documents "github.com/CharitonMedia/togavsu-documents"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func (k *kit) drafts(who, query string) []string {
	k.t.Helper()
	var out struct {
		Data []documents.Draft `json:"data"`
	}
	k.decode(k.want(k.do(who, "GET", "/api/drafts"+query, "", nil), http.StatusOK), &out)
	var ids []string
	for _, d := range out.Data {
		ids = append(ids, d.FileID)
	}
	sort.Strings(ids)
	return ids
}

// matterPages are the module's matter-screen pages.
var matterPages = []string{"/matter", "/matter/new", "/matter/download", "/matter/versions", "/matter/recent"}

// MOD-DOC-26: a staff user reaches every matter's tab and module pages, and sees
// every matter's drafts in the tab and the widget.
func TestMODDOC26StaffSeesEveryMatter(t *testing.T) {
	k := installed(t)
	if r := k.Staff.Do("GET", "/modules/"+documents.ID+"/tabs/matter?matter_id="+url.QueryEscape(k.Open), nil); r.Code != http.StatusOK {
		t.Errorf("core matter tab: %d", r.Code)
	}
	tok := k.ctx(coretest.Staff, k.Open)
	if r := k.doTok(tok, "GET", "/matter/versions?matter_id="+k.Open, nil); r.Code != http.StatusOK {
		t.Errorf("staff on the matter: %d %s", r.Code, r.Body)
	}

	k.needsGeneration()
	second, _ := k.Matter("Estate of Second", "", nil)
	tm := k.template(coretest.Attorney, "Letter", docx(para("{{matter_number}}")), nil)
	var open, other documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": tm.ID}), http.StatusCreated), &open)
	k.decode(k.want(k.generate(coretest.Attorney, second, map[string]any{"template_id": tm.ID}), http.StatusCreated), &other)
	if got := k.drafts(coretest.Staff, ""); len(got) != 2 {
		t.Fatalf("staff drafts %v", got)
	}
	if w := k.want(k.do(coretest.Staff, "GET", "/widget/drafts", "", nil), http.StatusOK); !strings.Contains(w.Body, second) || !strings.Contains(w.Body, k.Open) {
		t.Fatal("the widget leaves out a draft")
	}
}

// MOD-DOC-25: Mark final sets the core status and drops the file from the default list;
// Mark draft returns it.
func TestMODDOC25MarkFinal(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	tm := k.template(coretest.Attorney, "Letter", docx(para("{{matter_number}}")), nil)
	var run documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": tm.ID}), http.StatusCreated), &run)
	id := run.FileIDs[0]
	k.want(k.do(coretest.Attorney, "POST", "/api/drafts/"+id+"/status", "", map[string]string{"status": "final"}), http.StatusOK)
	if n := k.Count(`SELECT count(*) FROM core.files WHERE id = $1 AND status = 'final' AND lower(name) NOT LIKE '%final%'`, id); n != 1 {
		t.Fatal("the core status is not final, or the name changed")
	}
	if got := k.drafts(coretest.Attorney, ""); len(got) != 0 {
		t.Fatalf("drafts after final %v", got)
	}
	if got := k.drafts(coretest.Attorney, "?status=final"); len(got) != 1 {
		t.Fatalf("final filter %v", got)
	}
	k.want(k.do(coretest.Attorney, "POST", "/api/drafts/"+id+"/status", "", map[string]string{"status": "draft"}), http.StatusOK)
	if got := k.drafts(coretest.Attorney, ""); len(got) != 1 {
		t.Fatalf("drafts after draft %v", got)
	}
}

// MOD-DOC-27: the widget's click-through opens the drafts tab with matter_id, and the
// tab shows only that matter's drafts.
func TestMODDOC27WidgetLink(t *testing.T) {
	k := installed(t)
	k.needsGeneration()
	w := k.world()
	tm := k.template(coretest.Attorney, "Letter", docx(para("{{matter_number}}")), nil)
	var one, other documents.Run
	k.decode(k.want(k.generate(coretest.Attorney, w.Matter, map[string]any{"template_id": tm.ID}), http.StatusCreated), &one)
	k.decode(k.want(k.generate(coretest.Attorney, k.Open, map[string]any{"template_id": tm.ID}), http.StatusCreated), &other)
	wd := k.want(k.do(coretest.Attorney, "GET", "/widget/drafts", "", nil), http.StatusOK)
	if !strings.Contains(wd.Body, "/modules/documents/tabs/drafts?matter_id="+w.Matter) {
		t.Fatalf("widget link:\n%s", wd.Body)
	}
	page := k.want(k.do(coretest.Attorney, "GET", "/drafts?matter_id="+w.Matter, "", nil), http.StatusOK)
	if !strings.Contains(page.Body, one.FileIDs[0]) || strings.Contains(page.Body, other.FileIDs[0]) {
		t.Fatalf("drafts tab:\n%s", page.Body)
	}
	// Following the link in the frame is the frame bridge's navigate message: the core's
	// widget frame carries the bridge, and the core's drafts tab with matter_id frames
	// the module page that shows only that matter's drafts.
	widget := k.As(coretest.Attorney).Must(http.StatusOK, "GET", "/modules/"+documents.ID+"/widgets/drafts", nil)
	if !strings.Contains(widget.Body, "togavsu:navigate") {
		t.Fatalf("the core's widget frame carries no frame bridge:\n%s", widget.Body)
	}
	tab := k.want(k.Tab(coretest.Attorney, documents.ID, "drafts", w.Matter), http.StatusOK)
	if !strings.Contains(tab.Body, one.FileIDs[0]) || strings.Contains(tab.Body, other.FileIDs[0]) {
		t.Fatalf("drafts tab through the core:\n%s", tab.Body)
	}
}

package acceptance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func TestModuleFrameCredentials(t *testing.T) {
	k := installed(t)
	file := k.file(coretest.Attorney, k.Open, "Motion.docx", []byte("motion"), nil)
	tok := k.ctx(coretest.Staff, "")
	path := "/api/files/" + file + "/versions/1/note"
	body := map[string]string{"note": "Saved from the sandbox"}
	for _, csrf := range []string{"", k.Staff.CSRF} {
		r := k.Staff.Do("POST", at(path, tok), body, "X-CSRF-Token", csrf)
		if r.Code != http.StatusForbidden || !strings.Contains(r.Body, "csrf_required") {
			t.Fatalf("cookie frame write: %d %s", r.Code, r.Body)
		}
	}
	k.want(k.doTok("", "POST", path, body), http.StatusUnauthorized)
	if n := k.moduleCount(`SELECT count(*) FROM version_notes WHERE file_id = $1`, file); n != 0 {
		t.Fatal("a refused frame write saved a note")
	}
	k.want(k.doTok(tok, "POST", path, body), http.StatusOK)
	if n := k.moduleCount(`SELECT count(*) FROM version_notes WHERE file_id = $1 AND note = $2 AND updated_by = $3`, file, body["note"], k.Staff.ID); n != 1 {
		t.Fatal("sandbox note or its viewer attribution was not saved")
	}
}

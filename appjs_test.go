package documents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The page script keeps the context token fresh: it asks the core frame for a new one
// (togavsu:context.refresh) on a timer and when the page comes back into view, and
// writes the answer into every form's context field and every link. Answers from
// anywhere but the parent frame, or to a request it never made, change nothing.
// The script runs in node against a small stand-in for the browser.
func TestAppJSRefreshesContext(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("this test runs the page script in node: install node")
	}
	script, err := pagesFS.ReadFile("pages/app.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "app.js")
	if err := os.WriteFile(app, script, 0o600); err != nil {
		t.Fatal(err)
	}
	harness := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harness, []byte(appJSHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, harness, app).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("page script: %v\n%s", err, out)
	}
}

const appJSHarness = `
const fs = require("fs");
const assert = require("assert");
const listeners = { window: {}, document: {} };
const posted = [];
let timer = null;
const field = { value: "old" };
const link = { href: "/m/documents/templates?context=old&q=a", getAttribute() { return this.href; }, setAttribute(_, v) { this.href = v; } };
const parent = { postMessage(m) { posted.push(m); } };
global.window = {
  parent,
  addEventListener(t, f) { listeners.window[t] = f; },
};
global.document = {
  visibilityState: "visible",
  addEventListener(t, f) { (listeners.document[t] = listeners.document[t] || []).push(f); },
  querySelectorAll(sel) {
    if (sel === "input[name=context]") return [field];
    if (sel === "a[href*='context=']") return [link];
    return [];
  },
};
global.setInterval = (f) => { timer = f; };
eval(fs.readFileSync(process.argv[2], "utf8"));

assert.ok(timer, "no refresh timer");
timer();
assert.strictEqual(posted.length, 1);
const req = posted[0];
assert.strictEqual(req.type, "togavsu:context.refresh");

// An answer from another window, or to an unknown request, is ignored.
listeners.window.message({ source: {}, data: { type: "togavsu:context.token", request_id: req.request_id, token: "evil" } });
listeners.window.message({ source: parent, data: { type: "togavsu:context.token", request_id: "other", token: "evil" } });
assert.strictEqual(field.value, "old");

// The parent's answer is written into fields and links, once.
listeners.window.message({ source: parent, data: { type: "togavsu:context.token", request_id: req.request_id, token: "fresh" } });
assert.strictEqual(field.value, "fresh");
assert.strictEqual(link.href, "/m/documents/templates?context=fresh&q=a");
listeners.window.message({ source: parent, data: { type: "togavsu:context.token", request_id: req.request_id, token: "again" } });
assert.strictEqual(field.value, "fresh");

// An error answer changes nothing.
listeners.window.focus();
const req2 = posted[1];
listeners.window.message({ source: parent, data: { type: "togavsu:context.error", request_id: req2.request_id, code: "session_expired" } });
assert.strictEqual(field.value, "fresh");

// Coming back into view asks again.
listeners.document.visibilitychange.forEach((f) => f());
assert.strictEqual(posted.length, 3);
console.log("ok");
`

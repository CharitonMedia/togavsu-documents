// The frame bridge (CC-6): ask the core page that frames this one to open the editor or
// navigate. The core checks each request as the viewer.
document.addEventListener("click", function (e) {
  var ed = e.target.closest("[data-editor]");
  if (ed) {
    e.preventDefault();
    window.parent.postMessage({ type: "togavsu:editor.open", file_id: ed.getAttribute("data-editor") }, "*");
    return;
  }
  var nav = e.target.closest("[data-navigate]");
  if (nav && window.parent !== window) {
    e.preventDefault();
    window.parent.postMessage({ type: "togavsu:navigate", page: nav.getAttribute("data-navigate"), params: { matter_id: nav.getAttribute("data-matter") } }, "*");
  }
});

// A context token lasts a few minutes, and a person can spend longer than that on a
// form. The page asks the core frame for a fresh token (togavsu:context.refresh) every
// minute and whenever the page comes back into view, and writes it into every form's
// context field and every link, so a form left open still submits. Nothing waits on
// the answer: an unanswered request leaves the page as it was.
(function () {
  if (window.parent === window) return;
  var seq = 0;
  var asked = {};
  function apply(token) {
    var fields = document.querySelectorAll("input[name=context]");
    for (var i = 0; i < fields.length; i++) fields[i].value = token;
    var links = document.querySelectorAll("a[href*='context=']");
    for (var j = 0; j < links.length; j++) {
      var href = links[j].getAttribute("href");
      var u = new URL(href, "http://frame.invalid");
      if (!u.searchParams.has("context")) continue;
      u.searchParams.set("context", token);
      links[j].setAttribute("href", u.pathname + u.search + u.hash);
    }
  }
  function refresh() {
    seq++;
    var id = "documents-" + seq;
    asked[id] = true;
    window.parent.postMessage({ type: "togavsu:context.refresh", request_id: id }, "*");
  }
  window.addEventListener("message", function (ev) {
    var d = ev.data;
    if (ev.source !== window.parent || !d || typeof d !== "object" || !asked[d.request_id]) return;
    delete asked[d.request_id];
    if (d.type === "togavsu:context.token" && typeof d.token === "string" && d.token !== "") apply(d.token);
  });
  setInterval(refresh, 60 * 1000);
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "visible") refresh();
  });
  window.addEventListener("focus", refresh);
})();

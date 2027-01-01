package browserwalk

// fetchJS sends a request from the page: method, address, body.
const fetchJS = `(async () => {
  const method = %[1]s, body = %[3]s;
  const init = {method, credentials: "same-origin"};
  if (body !== "") {
    init.body = body;
    init.headers = {"Content-Type": body.trimStart().startsWith("{") ? "application/json" : "application/x-www-form-urlencoded"};
  }
  const r = await fetch(%[2]s, init);
  return {status: r.status, redirected: r.redirected, url: r.url, body: (await r.text()).slice(0, 20000)};
})()`

// lookJS describes the page as a person sees it: its text, and what can be used on it.
// Each such element gets a number that click and type take. A link that would open a
// second tab opens here: there is one tab per role.
const lookJS = `(() => {
  const seen = (e) => { const b = e.getBoundingClientRect(), s = getComputedStyle(e);
    return b.width > 0 && b.height > 0 && s.visibility !== "hidden" && s.display !== "none"; };
  const short = (t) => (t || "").replace(/\s+/g, " ").trim().slice(0, 120);
  document.querySelectorAll("[data-qa-ref]").forEach((e) => e.removeAttribute("data-qa-ref"));
  document.querySelectorAll("a[target]").forEach((e) => e.removeAttribute("target"));
  const out = [];
  for (const e of document.querySelectorAll("a[href],button,input,select,textarea,summary,[role=button],[role=tab],[role=menuitem],[contenteditable=true]")) {
    if (out.length >= 250) break;
    if (!seen(e) || e.type === "hidden") continue;
    const n = out.length + 1;
    e.setAttribute("data-qa-ref", String(n));
    const label = e.getAttribute("aria-label") || (e.labels && e.labels[0] && e.labels[0].innerText) || e.innerText || e.placeholder || e.title || e.name;
    let line = n + " " + e.tagName.toLowerCase() + (e.type && e.tagName !== "BUTTON" ? "[" + e.type + "]" : "") + " \"" + short(label) + "\"";
    if (e.tagName === "A") line += " -> " + e.getAttribute("href").slice(0, 200);
    if ("value" in e && e.value && e.tagName !== "BUTTON") line += " value=\"" + short(e.value) + "\"";
    if (e.checked) line += " checked";
    if (e.disabled) line += " disabled";
    out.push(line);
  }
  return {url: location.href, title: document.title, text: (document.body ? document.body.innerText : "").slice(0, 15000), elements: out};
})()`

// chooseJS picks an option of a select by its text or value: element number, option.
const chooseJS = `(() => {
  const e = document.querySelector('[data-qa-ref="%s"]'), want = %s;
  if (!e || e.tagName !== "SELECT") return "that element is no select";
  const o = [...e.options].find((o) => o.value === want || o.text.trim() === want);
  if (!o) return "it has no such option; it has: " + [...e.options].map((o) => o.text.trim()).join(", ");
  e.value = o.value;
  e.dispatchEvent(new Event("input", {bubbles: true}));
  e.dispatchEvent(new Event("change", {bubbles: true}));
  return "";
})()`

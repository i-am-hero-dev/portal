// iamhero UI helpers for htmx 2. Kept in one file instead of inline hx-on
// attributes so the pages work under a strict CSP and htmx history restore.

// Keep keyboard focus on a task row's button after the row is swapped.
document.addEventListener('htmx:beforeRequest', function (e) {
  var el = e.detail.elt;
  if (el && el.dataset && el.dataset.rowAction) {
    var row = el.closest('[id^="row-"]');
    window.__iamheroFocus = row ? { row: row.id, action: el.dataset.rowAction } : null;
  }
});
document.addEventListener('htmx:afterSwap', function () {
  var f = window.__iamheroFocus;
  if (!f) return;
  window.__iamheroFocus = null;
  var btn = document.querySelector('#' + CSS.escape(f.row) + ' [data-row-action="' + f.action + '"]');
  if (btn) btn.focus();
});

// Capture forms (data-capture="<status element id>"): reset on success and
// announce the result in an aria-live region.
document.addEventListener('htmx:afterRequest', function (e) {
  var form = e.detail.elt;
  if (!(form instanceof HTMLFormElement) || !form.hasAttribute('data-capture')) return;
  var status = document.getElementById(form.getAttribute('data-capture'));
  if (e.detail.successful) {
    form.reset();
    var empty = document.getElementById('inbox-empty');
    if (empty) empty.remove();
    if (status) status.textContent = 'Added to inbox';
  } else if (status) {
    status.textContent = 'Could not add — try again';
  }
  if (status) setTimeout(function () { status.textContent = ''; }, 3000);
});

// Arriving on /inbox#capture (the "i" hotkey) puts the cursor in the capture box.
document.addEventListener('DOMContentLoaded', function () {
  if (location.hash !== '#capture') return;
  var cap = document.getElementById('capture');
  if (cap) cap.focus();
});

// Hotkeys shown in the status bar: "i" opens the inbox with its capture box focused,
// "/" opens the search sheet. Ignored while typing in a field.
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var tag = (e.target && e.target.tagName) || '';
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (e.target && e.target.isContentEditable)) return;
  var target = null;
  // "i" goes to the Inbox page's capture box (the top bar no longer captures).
  if (e.key === 'i') {
    var cap = document.getElementById('capture');
    if (cap) { e.preventDefault(); cap.focus(); return; }
    e.preventDefault();
    location.assign('/inbox#capture');
    return;
  }
  // "/" opens the global search sheet (top bar); a click opens it the same way as the button.
  if (e.key === '/') {
    var sb = document.querySelector('[data-dialog-open="search-dialog"]');
    if (sb) { e.preventDefault(); sb.focus(); sb.click(); return; }
  }
  // 1..7 open the view with that number in the sidebar (the digit before its label).
  if (/^[1-9]$/.test(e.key)) {
    var keys = document.querySelectorAll('#gtd-sidebar .t-nav .t-k');
    for (var i = 0; i < keys.length; i++) {
      if (keys[i].textContent === e.key) { e.preventDefault(); keys[i].closest('a').click(); return; }
    }
  }
  if (target) { e.preventDefault(); target.focus(); }
});

// List hotkeys (legend in the status bar): j/k move the current row, x
// completes it, f flags it, Enter opens it (detail column on wide screens),
// Esc closes the column, g then c goes to Contexts. The current row is
// kept by id, because completing or flagging swaps the row element.
var curRowID = null;
function listRows() { return Array.prototype.slice.call(document.querySelectorAll('tr[id^="row-"]')); }
function markCur(id, scroll) {
  curRowID = id;
  document.querySelectorAll('tr.t-cur').forEach(function (r) { r.classList.remove('t-cur'); });
  var row = id && document.getElementById(id);
  if (row) { row.classList.add('t-cur'); if (scroll) row.scrollIntoView({ block: 'nearest' }); }
}
document.addEventListener('htmx:afterSwap', function (e) {
  if (curRowID) markCur(curRowID, false);
  // A row action (x, f) changed the task whose panel is open in the detail
  // column: reload the panel, or it keeps showing the old status.
  var t = e.detail.target;
  if (peekURL && t && t.id && t.id.indexOf('row-') === 0 && t.id === peekRowID) {
    htmx.ajax('GET', peekURL, { target: '#t-detail', swap: 'innerHTML' });
  }
});
var gPending = false;
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var t = e.target, tag = (t && t.tagName) || '';
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (t && t.isContentEditable)) return;
  if (gPending) {
    gPending = false;
    if (e.key === 'c') {
      e.preventDefault();
      var link = document.querySelector('#gtd-sidebar a[href="/contexts"]');
      if (link) link.click(); else window.location.href = '/contexts';
      return;
    }
  }
  if (e.key === 'g') { gPending = true; setTimeout(function () { gPending = false; }, 1000); return; }
  if (e.key === 'Escape') { closePeek(); return; }
  var rows = listRows();
  if (!rows.length) return;
  var i = rows.findIndex(function (r) { return r.id === curRowID; });
  var cur = i >= 0 ? rows[i] : null;
  if (e.key === 'j' || e.key === 'k') {
    e.preventDefault();
    var n = e.key === 'j' ? Math.min(i + 1, rows.length - 1) : Math.max(i - 1, 0);
    markCur(rows[n < 0 ? 0 : n].id, true);
  } else if (cur && (e.key === 'x' || e.key === 'f')) {
    e.preventDefault();
    var btn = cur.querySelector('[data-row-action="' + (e.key === 'x' ? 'check' : 'flag') + '"]');
    if (btn) btn.click();
  } else if (cur && e.key === 'Enter' && !(tag === 'A' || tag === 'BUTTON')) {
    // Enter on a focused link or button keeps its own job (open the page,
    // toggle the checkbox); only a bare row selection peeks.
    e.preventDefault();
    if (!peekRow(cur)) { var a = cur.querySelector('a.t-row-title'); if (a) a.click(); }
  }
});

// Keep keyboard focus across htmx swaps: track the last focused element's
// id (focusin, because hx-disabled-elt blurs the button before the request
// starts) and, if a swap left focus on <body>, put it back on the new
// element with the same id (e.g. a PAUSE button that became RESUME).
var lastFocusID = null;
document.addEventListener('focusin', function (e) {
  lastFocusID = e.target && e.target.id ? e.target.id : null;
});
document.addEventListener('htmx:afterSettle', function () {
  var a = document.activeElement;
  if (lastFocusID && (!a || a === document.body)) {
    var el = document.getElementById(lastFocusID);
    if (el) el.focus();
  }
});

// Sidebar: hx-preserve keeps it across boosted page changes (no flash of
// the static placeholder); after each navigation it refreshes in the
// background so counts and the current-page mark follow.
document.addEventListener('htmx:pushedIntoHistory', function () {
  htmx.trigger(document.body, 'gtd-nav');
});

// Failed htmx requests (422 validation, 403, 404…): show the server's
// message (X-Error header, set by the hub error handler) at the top of
// the form that sent it, instead of failing silently. Cleared on the
// next successful request from that form.
document.addEventListener('htmx:responseError', function (e) {
  var xhr = e.detail.xhr;
  var raw = xhr.getResponseHeader('X-Error');
  var msg = raw ? decodeURIComponent(raw.replace(/\+/g, ' ')) : 'Request failed (' + xhr.status + ')';
  // A lazy block shows its failure in its own placeholder, not in a panel around it.
  var host = isLazyBlock(e.detail.elt) ? e.detail.elt : (e.detail.elt.closest('form') || e.detail.elt.closest('.t-panel') || e.detail.elt);
  var box = host.querySelector(':scope > .t-form-error');
  if (!box) {
    box = document.createElement('p');
    box.className = 't-form-error';
    box.setAttribute('role', 'alert');
    host.prepend(box);
  }
  box.textContent = lazyPrefix(e.detail.elt) + msg;
  addLazyRetry(e.detail.elt, box);
  // On a long list the form that failed can sit above the viewport: bring
  // the message into view (a no-op when it is already visible).
  if (box.scrollIntoView) box.scrollIntoView({ block: 'nearest' });
});

// A lazy block is a placeholder that fetches itself on load (hx-get with
// hx-trigger "load"). When that fetch fails (429, 5xx, network) htmx swaps
// nothing, so the page would look complete with the block missing: say so,
// and give a RETRY that asks for the block again (handlers.js).
function isLazyBlock(elt) {
  var trig = elt.getAttribute && elt.getAttribute('hx-trigger');
  return !!trig && elt.hasAttribute('hx-get') && /(^|[\s,])load([\s,[]|$)/.test(trig);
}
// lazyPrefix names the block that failed, from its id ("task-tier" -> "tier"),
// so two failure lines on one page do not read the same.
function lazyPrefix(elt) {
  if (!isLazyBlock(elt) || !elt.id) return '';
  return "Couldn't load " + elt.id.replace(/^task-/, '').replace(/-/g, ' ') + ': ';
}
function addLazyRetry(elt, box) {
  if (!isLazyBlock(elt) || box.querySelector('[data-lazy-retry]')) return;
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 't-btn t-btn-sm';
  btn.setAttribute('data-lazy-retry', '');
  btn.textContent = 'RETRY';
  box.append(' ', btn);
  // A retry that failed again puts the line back: keep the keyboard where it was.
  if (elt.hasAttribute('data-lazy-retrying')) {
    elt.removeAttribute('data-lazy-retrying');
    btn.focus();
  }
}
// No answer at all (offline, connection reset, timeout): there is no
// response to read a message from.
['htmx:sendError', 'htmx:timeout'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var elt = e.detail.elt;
    if (!isLazyBlock(elt)) return;
    var box = elt.querySelector(':scope > .t-form-error');
    if (!box) {
      box = document.createElement('p');
      box.className = 't-form-error';
      box.setAttribute('role', 'alert');
      elt.prepend(box);
    }
    box.textContent = (lazyPrefix(elt) || "Couldn't load this block: ") + 'no answer from the server.';
    addLazyRetry(elt, box);
  });
});
document.addEventListener('htmx:afterRequest', function (e) {
  if (!e.detail.successful) return;
  var host = e.detail.elt.closest && e.detail.elt.closest('form');
  var box = host && host.querySelector(':scope > .t-form-error');
  if (box) box.remove();
});

// Links panel (task/views/link_panel.templ): opening the add form focuses
// the URL field; Esc inside it closes the form and returns to the "+ LINK"
// chip; after a save or delete the panel is re-rendered, so focus goes back
// to the chip instead of being lost on <body>.
document.addEventListener('toggle', function (e) {
  var d = e.target;
  if (d.classList && d.classList.contains('t-link-add') && d.open) {
    var u = d.querySelector('input[name="url"]');
    if (u) u.focus();
  }
}, true);
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape') return;
  var d = e.target.closest && e.target.closest('.t-link-add');
  if (!d || !d.open) return;
  d.open = false;
  var s = d.querySelector('summary');
  if (s) s.focus();
});
document.addEventListener('htmx:afterSwap', function (e) {
  // outerHTML swap: detail.target is the detached old node, so look it up again.
  if (e.detail.target && e.detail.target.id === 'task-links') {
    // Only after a save/delete from inside the panel: the first lazy load
    // is sent by the #task-links placeholder itself, and focusing then
    // scrolled every task page down to LINKS on open.
    var elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    if (!elt || elt.id === 'task-links') return;
    var t = document.getElementById('task-links');
    var s = t && t.querySelector('button[data-toggle="link-add"], .t-link-add > summary');
    if (s) s.focus();
  }
});

// Show/hide toggles (HERO-316): a button[data-toggle=ID] shows or hides
// the element ID (its add form), sets aria-expanded and focuses the form's
// first field; Esc inside the shown element hides it and returns focus to
// the button. Used where a <details> summary would hold other controls.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('button[data-toggle]');
  if (!b) return;
  var t = document.getElementById(b.getAttribute('data-toggle'));
  if (!t) return;
  t.hidden = !t.hidden;
  b.setAttribute('aria-expanded', String(!t.hidden));
  if (!t.hidden) {
    var f = t.querySelector('[data-focus], textarea, input:not([type=hidden]), select');
    if (f) f.focus();
  }
});
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape') return;
  var t = e.target.closest && e.target.closest('[id]');
  while (t && !document.querySelector('button[data-toggle="' + t.id + '"]')) {
    t = t.parentElement && t.parentElement.closest('[id]');
  }
  if (!t || t.hidden) return;
  var b = document.querySelector('button[data-toggle="' + t.id + '"]');
  t.hidden = true;
  b.setAttribute('aria-expanded', 'false');
  b.focus();
});

// Clickable rows (pattern from gandalf's clickable-row.js): a click
// anywhere on an element with data-href opens it, except on controls
// inside the row (links, buttons, inputs, labels, selects) or while the
// user is selecting text. Cmd/Ctrl/middle click opens a new tab. Keyboard
// users keep the real <a> inside the row. Navigation goes through that
// link when there is one, so hx-boost swaps the page instead of a reload.
(function () {
  var controls = 'a, button, input, select, textarea, label, summary, [data-no-row-click]';
  function open(e) {
    var row = e.target.closest('[data-href]');
    if (!row || e.target.closest(controls)) return;
    if (window.getSelection && String(window.getSelection()).length > 0) return;
    var href = row.getAttribute('data-href');
    if (!href) return;
    if (e.metaKey || e.ctrlKey || e.button === 1) {
      window.open(href, '_blank', 'noopener');
      return;
    }
    if (e.button !== 0) return;
    var link = row.querySelector('a[href="' + CSS.escape(href) + '"]');
    if (link) link.click(); else window.location.href = href;
  }
  document.addEventListener('click', open);
  document.addEventListener('auxclick', function (e) { if (e.button === 1) open(e); });
})();

// Detail column (wide screens, list pages): a click on a task row loads
// the task panel into #t-detail instead of leaving the list. Below 1280px
// the column is hidden and the click navigates as before. Cmd/Ctrl click
// and middle click still open the task page in a new tab.
var wideQuery = window.matchMedia('(min-width: 1280px)');
var peekURL = null, peekRowID = null; // the open panel's URL and its list row, to refresh it after x/f
var peekEmpty = null; // the server-rendered "pick a row" line, restored on close
function closePeek() {
  var box = document.getElementById('t-detail');
  peekURL = peekRowID = null;
  if (box && peekEmpty !== null) box.innerHTML = peekEmpty;
}
function peekRow(row) {
  var box = document.getElementById('t-detail');
  if (!row || !box || !wideQuery.matches || !row.dataset.peek) return false;
  if (!box.querySelector('[data-peek-close]')) peekEmpty = box.innerHTML;
  markCur(row.id, false);
  peekURL = row.dataset.peek; peekRowID = row.id;
  htmx.ajax('GET', row.dataset.peek, { target: '#t-detail', swap: 'innerHTML' });
  return true;
}
document.addEventListener('click', function (e) {
  if (e.target.closest && e.target.closest('[data-peek-close]')) { closePeek(); return; }
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  var row = e.target.closest('tr[data-peek]');
  if (!row) return;
  // Links and controls inside the row keep their own job: the key and the
  // title open the task page; only a click on the rest of the row peeks.
  if (e.target.closest('a, button, input, select, textarea, label, summary')) return;
  if (peekRow(row)) { e.preventDefault(); e.stopPropagation(); }
}, true);

// Paste a screenshot on a task page: Cmd/Ctrl+V with an image on the
// clipboard uploads it to the Attachments panel (internal/attachment).
// Pasting into a text field keeps working as usual.
document.addEventListener('paste', function (e) {
  var panel = document.getElementById('task-attachments');
  var url = panel && panel.getAttribute('data-attach-url');
  if (!url || !e.clipboardData) return;
  var t = e.target;
  if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
  var files = [];
  for (var i = 0; i < e.clipboardData.items.length; i++) {
    var it = e.clipboardData.items[i];
    if (it.kind === 'file' && it.type.indexOf('image/') === 0) files.push(it.getAsFile());
  }
  if (!files.length) return;
  e.preventDefault();
  var fd = new FormData();
  files.forEach(function (f) { fd.append('file', f, f.name || 'image.png'); });
  fetch(url, { method: 'POST', body: fd, headers: { 'HX-Request': 'true' } }).then(function (r) {
    return r.text().then(function (html) {
      if (!r.ok) {
        var raw = r.headers.get('X-Error');
        var box = panel.querySelector(':scope > .t-form-error') || panel.insertBefore(document.createElement('p'), panel.children[1] || null);
        box.className = 't-form-error';
        box.setAttribute('role', 'alert');
        box.textContent = raw ? decodeURIComponent(raw.replace(/\+/g, ' ')) : 'Upload failed (' + r.status + ')';
        return;
      }
      panel.outerHTML = html;
      htmx.process(document.getElementById('task-attachments'));
      attachmentsSwapped('Image added');
    });
  });
});

// After the Attachments panel is swapped (upload, delete, paste): say what
// happened to screen readers and put focus back on the panel heading,
// since the control that had focus is gone.
function attachmentsSwapped(msg) {
  var st = document.getElementById('att-status');
  if (st) st.textContent = msg;
  var h = document.getElementById('att-h');
  if (h) h.focus();
}
document.addEventListener('htmx:afterSwap', function (e) {
  var src = e.detail.requestConfig && e.detail.requestConfig.elt;
  var msg = src && src.getAttribute && src.getAttribute('data-att-status');
  if (msg && e.detail.successful !== false) attachmentsSwapped(msg);
});

// Assistant tab (internal/assistant): send a message, stream the answer.
// The stream is NDJSON lines {role,text,tool,input}; they are shown with
// textContent only (no HTML from the stream). When the turn ends the
// panel is re-fetched, so the final answer appears as rendered markdown.
function assistantStatus(msg) {
  var st = document.getElementById('asst-status');
  if (!st) {
    st = document.createElement('p');
    st.id = 'asst-status'; st.className = 'sr-only'; st.setAttribute('role', 'status');
    document.body.appendChild(st);
  }
  st.textContent = msg;
}
function assistantScroll() {
  var log = document.querySelector('#assistant .t-asst-log');
  if (log) log.scrollTop = log.scrollHeight;
}
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.target && e.target.id === 'assistant') assistantScroll();
});
// Thumbnails grow the log when they load; keep the newest message in view.
document.addEventListener('load', function (e) {
  if (e.target && e.target.matches && e.target.matches('#assistant .t-asst-att img')) assistantScroll();
}, true);
document.addEventListener('submit', function (e) {
  var form = e.target.closest('[data-assistant-form]');
  if (!form) return;
  e.preventDefault();
  e.stopPropagation();
  var panel = form.closest('#assistant');
  var url = panel.getAttribute('data-assistant-url');
  var log = panel.querySelector('.t-asst-log');
  var box = form.querySelector('textarea');
  var text = box.value.trim();
  var picker = form.querySelector('input[type=file]');
  var nfiles = picker ? picker.files.length : 0;
  if (!text && !nfiles) return;
  var body = new FormData(form); // message + files (HERO-126)
  var btn = form.querySelector('button[type=submit]');
  var failed = false;
  btn.disabled = true; box.value = '';
  var lastErr = '';
  // A turn changed the task when it succeeded (the message and any files
  // are stored) or called a tool; only then reload the task sheet, which
  // would otherwise wipe the error and the draft of a refused message.
  var changed = false;
  function add(cls, txt, bold) {
    if (cls === 't-asst-err') lastErr = txt;
    var li = document.createElement('li');
    li.className = cls;
    if (bold) { var b = document.createElement('b'); b.textContent = bold; li.appendChild(b); li.appendChild(document.createTextNode(' ')); }
    li.appendChild(document.createTextNode(txt || ''));
    log.appendChild(li);
    log.scrollTop = log.scrollHeight;
    return li;
  }
  var names = [];
  for (var fi = 0; fi < nfiles; fi++) names.push(picker.files[fi].name);
  add('t-asst-me', text + (names.length ? (text ? '  ' : '') + '▤ ' + names.join(', ') : ''));
  var thinking = add('t-asst-wait', 'thinking…');
  assistantStatus('assistant is thinking');
  fetch(url, { method: 'POST', headers: { 'HX-Request': 'true' }, body: body })
    .then(function (r) {
      if (!r.ok || !r.body) { failed = true; add('t-asst-err', r.headers.get('X-Error') ? decodeURIComponent(r.headers.get('X-Error').replace(/\+/g, ' ')) : 'Request failed (' + r.status + ')'); return; }
      var reader = r.body.getReader(), dec = new TextDecoder(), buf = '';
      function pump() {
        return reader.read().then(function (res) {
          if (res.done) return;
          buf += dec.decode(res.value, { stream: true });
          var lines = buf.split('\n'); buf = lines.pop();
          lines.forEach(function (ln) {
            if (!ln.trim()) return;
            var m; try { m = JSON.parse(ln); } catch (_) { return; }
            if (m.role === 'user') return; // already shown
            if (m.role === 'tool') { changed = true; }
            if (m.role === 'tool') { log.insertBefore(thinking, null); add('t-asst-tool', m.input, m.tool); log.appendChild(thinking); return; }
            if (thinking) { thinking.remove(); thinking = null; }
            if (m.role === 'error') { failed = true; add('t-asst-err', m.text); }
            else add('t-asst-ai', m.text);
          });
          return pump();
        });
      }
      return pump();
    })
    .catch(function () { failed = true; add('t-asst-err', 'Connection lost'); })
    .finally(function () {
      if (thinking) thinking.remove();
      var draft = failed ? text : '';
      htmx.ajax('GET', url, { target: '#assistant', swap: 'outerHTML' }).then(function () {
        var t = document.querySelector('#assistant textarea');
        if (t) { t.value = draft; t.focus(); }
        // A refused message is not stored, so the re-rendered log lacks its
        // error; show it again so the failure is never silent.
        var nlog = document.querySelector('#assistant .t-asst-log');
        if (failed && lastErr && nlog && !nlog.lastElementChild?.classList.contains('t-asst-err')) {
          var li = document.createElement('li'); li.className = 't-asst-err'; li.setAttribute('role', 'alert'); li.textContent = lastErr; nlog.appendChild(li);
        }
        assistantScroll();
        assistantStatus(failed ? 'the assistant failed; your message is back in the box' : 'answer ready');
      }).catch(function () { btn.disabled = false; box.value = draft; });
      if (!failed || changed) htmx.trigger(document.body, 'task-changed');
    });
}, true);
// Drag & drop files onto the assistant form adds them to its picker. Only
// file drags are handled: dragging text into the box still works.
['dragover', 'dragleave', 'drop'].forEach(function (type) {
  document.addEventListener(type, function (e) {
    var form = e.target.closest && e.target.closest('[data-assistant-form]');
    if (!form || !e.dataTransfer || Array.prototype.indexOf.call(e.dataTransfer.types || [], 'Files') < 0) return;
    var input = form.querySelector('input[type=file][data-paste-files]');
    if (!input) return;
    e.preventDefault();
    if (type === 'dragover') { form.classList.add('t-drop'); return; }
    if (type === 'dragleave') { if (!form.contains(e.relatedTarget)) form.classList.remove('t-drop'); return; }
    form.classList.remove('t-drop');
    if (!e.dataTransfer.files.length || typeof DataTransfer === 'undefined') return;
    var dt = new DataTransfer();
    for (var i = 0; i < input.files.length; i++) dt.items.add(input.files[i]);
    for (var j = 0; j < e.dataTransfer.files.length; j++) dt.items.add(e.dataTransfer.files[j]);
    input.files = dt.files;
    renderPickedFiles(input);
  });
});
document.addEventListener('dragend', function () {
  document.querySelectorAll('[data-assistant-form].t-drop').forEach(function (f) { f.classList.remove('t-drop'); });
});
document.addEventListener('keydown', function (e) {
  var box = e.target.closest && e.target.closest('[data-assistant-form] textarea');
  if (box && (e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); box.form.requestSubmit(); }
});

// The run log tail (HERO-167) follows the newest line like `tail -f`, unless
// the reader scrolled up: then the swap keeps their place. Focus on the box
// survives the swap too (the box is replaced on every push).
var runLogView = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var old = e.target && e.target.id === 'task-runlog' ? e.target.querySelector('.t-runlog') : null;
  runLogView = old ? {
    top: old.scrollTop,
    atEnd: old.scrollHeight - old.scrollTop - old.clientHeight < 4,
    focused: document.activeElement === old
  } : null;
});
document.addEventListener('htmx:load', function (e) {
  var el = e.target;
  var logs = el && el.querySelectorAll ? el.querySelectorAll('.t-runlog') : [];
  for (var i = 0; i < logs.length; i++) {
    var view = runLogView;
    logs[i].scrollTop = view && !view.atEnd ? view.top : logs[i].scrollHeight;
    if (view && view.focused) logs[i].focus({ preventScroll: true });
  }
  runLogView = null;
});

// The room log reads like IRC: the newest line at the bottom. A refresh keeps
// the reader's place when they scrolled up, else it follows the newest line.
var roomLogView = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var old = e.target && e.target.id === 'room-live' ? e.target.querySelector('.t-roomlog') : null;
  roomLogView = old ? { top: old.scrollTop, atEnd: old.scrollHeight - old.scrollTop - old.clientHeight < 4 } : null;
});
document.addEventListener('htmx:load', function (e) {
  var logs = e.target && e.target.querySelectorAll ? e.target.querySelectorAll('.t-roomlog') : [];
  for (var i = 0; i < logs.length; i++) {
    logs[i].scrollTop = roomLogView && !roomLogView.atEnd ? roomLogView.top : logs[i].scrollHeight;
  }
  if (logs.length) roomLogView = null;
});

// ---------------------------------------------------------------------------
// Live updates (HERO-38)
//
// One EventSource per tab (/events/stream, opened where the dashboard layout
// renders [data-live-stream]). The server only says "something changed":
//   gtd-changed            -> body event "gtd-changed" (sidebar, lists, ...)
//   task-changed  <id>     -> body event "task-changed-<id>"
//   agent-activity <id>    -> body event "agent-activity-<id>"
//   run-changed <id>       -> body event "run-changed-<id>"
//   run-log <id>           -> body event "run-log-<id>" (new run output, HERO-167)
//   feedback-changed       -> body event "feedback-changed" (feedback page, HERO-320)
//   room-line <ROOM>      -> body event "room-line-<ROOM>" (a line said in a room, e.g. HERO-12)
//   task-panel "<id> <panel>" -> body event "task-panel-<panel>-<id>": one named
//                             part of the task page changed (comments, related, subtasks)
// Cards listen for those through hx-trigger "... from:body" and re-fetch
// their own fragment. Bursts are collapsed: one event per name per 700 ms.
// window.iamStreamOff is true while the stream is down; cards use it in an
// hx-trigger filter to fall back to a slow poll. html[data-stream] drives
// the grey state of the freshness dots.
// ---------------------------------------------------------------------------
(function () {
  var es = null;
  var wasUp = false;
  var pending = {};
  var lastBeat = Date.now();
  window.iamStreamOff = false;

  function emit(name) {
    if (pending[name]) return; // the queued trigger will see the newest data
    pending[name] = setTimeout(function () {
      delete pending[name];
      htmx.trigger(document.body, name);
    }, 700);
  }

  function setState(up) {
    window.iamStreamOff = !up;
    document.documentElement.dataset.stream = up ? 'live' : 'off';
    updateTips();
  }

  function listen(source, event, name) {
    source.addEventListener(event, function (e) {
      var id = (e.data || '').trim();
      if (name && !/^[0-9a-f]{24}$/.test(id)) return; // ids are hex; never build an event name from anything else
      emit(name ? name + '-' + id : event);
    });
  }

  function connect() {
    if (es || !document.querySelector('[data-live-stream]')) return;
    var source = new EventSource('/events/stream');
    es = source;
    source.addEventListener('ping', function () { lastBeat = Date.now(); });
    source.onopen = function () {
      lastBeat = Date.now();
      var recovered = wasUp === false && window.iamStreamOff === true;
      wasUp = true;
      setState(true);
      // Anything may have changed while the stream was down: refresh the cards once.
      if (recovered) { emit('gtd-changed'); emit('task-changed'); emit('run-changed'); emit('feedback-changed'); emit('task-panel'); emit('room-line'); }
    };
    source.onerror = function () {
      setState(false);
      wasUp = false;
      // The browser retries by itself unless the server refused (CLOSED).
      if (source.readyState === EventSource.CLOSED) {
        es = null;
        setTimeout(connect, 15000);
      }
    };
    listen(source, 'gtd-changed', '');
    listen(source, 'task-changed', 'task-changed');
    listen(source, 'agent-activity', 'agent-activity');
    listen(source, 'run-changed', 'run-changed');
    listen(source, 'run-log', 'run-log');
    listen(source, 'feedback-changed', ''); // HERO-320: the feedback page
    // Data is a room name such as HERO or HERO-12; anything else never becomes an event name.
    // The pattern mirrors pkg/taskkey (project key, then an optional task number).
    source.addEventListener('room-line', function (e) {
      var name = (e.data || '').trim();
      if (/^[A-Z]{1,10}(?:[2-9]|[1-9][0-9]|100|X)?(-[1-9][0-9]{0,8})?$/.test(name)) emit('room-line-' + name);
    });
    // Data is "<24-hex id> <panel>"; both parts are checked before they go into an event name.
    source.addEventListener('task-panel', function (e) {
      var m = /^([0-9a-f]{24}) ([a-z]{1,20})$/.exec((e.data || '').trim());
      if (m) emit('task-panel-' + m[2] + '-' + m[1]);
    });
  }

  // iamBusy(sel): true while someone works in a form inside sel (focus in
  // it, or a field changed and not yet saved). Live cards put it in their
  // hx-trigger filter so a push never replaces what is being typed (HERO-320).
  window.iamBusy = function (sel) {
    var root = document.querySelector(sel);
    if (!root) return false;
    if (root.querySelector('form:focus-within')) return true;
    // An open help sheet (a modal dialog inside the card) must not be swapped away while it is read.
    if (root.querySelector('dialog[open]')) return true;
    // An opened disclosure the owner is reading or about to fill (data-busy-open).
    if (root.querySelector('details[open][data-busy-open]')) return true;
    var fields = root.querySelectorAll('form input, form textarea, form select');
    for (var i = 0; i < fields.length; i++) {
      var f = fields[i];
      // A form hidden with Esc still holds its text, but nobody is typing in it.
      if (f.closest('[hidden]')) continue;
      if (f.tagName === 'SELECT') {
        for (var j = 0; j < f.options.length; j++) if (f.options[j].selected !== f.options[j].defaultSelected) return true;
      } else if (f.type !== 'hidden' && f.value !== f.defaultValue) return true;
    }
    return false;
  };

  // iamFree(sel): true when nothing matches sel (no open editor, no focus
  // inside), so a live part may refresh. When something does, the skipped
  // push is remembered; once focus leaves the task head or description,
  // one refresh catches up. No skipped push, no refresh (HERO-320 review).
  var iamPending = false;
  window.iamFree = function (sel) {
    if (document.querySelector(sel)) { iamPending = true; return false; }
    return true;
  };
  document.addEventListener('focusout', function (e) {
    if (!iamPending) return;
    var part = e.target.closest && e.target.closest('#task-head, #task-desc');
    if (!part) return;
    setTimeout(function () {
      if (!iamPending) return;
      var still = document.querySelector('#task-head form, #task-head :focus, form#task-desc');
      if (!still) { iamPending = false; document.body.dispatchEvent(new CustomEvent('task-changed')); }
    }, 300);
  });

  // /contexts: after a save, merge or delete the server names where focus
  // goes and what to say in the panel's status line (HERO-319 review).
  document.addEventListener('ctx-done', function (e) {
    var d = e.detail || {};
    var el = d.focus && document.getElementById(d.focus);
    if (el) el.focus();
    var st = document.getElementById('contexts-status');
    if (st && d.msg) st.textContent = '· ' + d.msg;
  });
  // A refused delete or merge keeps the form; put focus back on its button
  // (it was disabled during the request, which drops focus to <body>).
  document.addEventListener('htmx:afterRequest', function (e) {
    var f = e.detail && e.detail.elt;
    if (!e.detail.failed || !f || !f.closest || !f.closest('#contexts')) return;
    setTimeout(function () { var b = f.querySelector('button'); if (b) b.focus(); }, 0);
  });
  // Escape closes an open context editor and returns to its "edit" link.
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    var d = e.target.closest && e.target.closest('#contexts details.t-ctx-edit[open]');
    if (!d) return;
    d.open = false;
    var s = d.querySelector('summary'); if (s) s.focus();
  });

  // Watchdog: the server pings every 25 s. A connection that went silent for
  // 70 s is half-open (laptop sleep, proxy) and the browser may never say so:
  // show offline and reconnect from scratch.
  setInterval(function () {
    if (!es || window.iamStreamOff || Date.now() - lastBeat < 70000) return;
    es.close();
    es = null;
    wasUp = false;
    setState(false);
    connect();
  }, 10000);

  // --- freshness dots (components.FreshDot) ---
  function tipText(dot) {
    var at = Number(dot.dataset.seen) || Date.now();
    var d = new Date(at);
    var clock = [d.getHours(), d.getMinutes(), d.getSeconds()].map(function (n) { return (n < 10 ? '0' : '') + n; }).join(':');
    var s = Math.max(0, Math.round((Date.now() - at) / 1000));
    var ago = s < 90 ? s + ' s ago' : Math.round(s / 60) + ' min ago';
    return window.iamStreamOff
      ? 'offline · last update ' + clock + ' · ' + ago
      : 'updated ' + clock + ' · ' + ago + ' · live';
  }

  function updateTips() {
    var dots = document.querySelectorAll('.t-fresh');
    for (var i = 0; i < dots.length; i++) {
      var dot = dots[i];
      var tip = dot.nextElementSibling;
      if (!tip || tip.offsetParent === null) continue; // only a visible popover needs text
      tip.textContent = tipText(dot);
      placeTip(tip);
    }
  }

  // The popover hangs from the dot's right edge; a dot near the left edge
  // (sidebar) or right edge would push it off screen, so shift it back in.
  function placeTip(tip) {
    tip.style.transform = '';
    var r = tip.getBoundingClientRect();
    var shift = 0;
    if (r.left < 4) shift = 4 - r.left;
    else if (r.right > window.innerWidth - 4) shift = window.innerWidth - 4 - r.right;
    if (shift) tip.style.transform = 'translateX(' + Math.round(shift) + 'px)';
  }

  // A dot seen for the first time is "fresh now": the card was just rendered.
  // Page load only stamps; swaps after load pulse.
  var bootAt = Date.now();
  function stampDots(pulse) {
    // The first swaps right after page load (sidebar "load" fetch) are not news.
    if (Date.now() - bootAt < 1500) pulse = false;
    var dots = document.querySelectorAll('.t-fresh:not([data-seen])');
    for (var i = 0; i < dots.length; i++) {
      dots[i].dataset.seen = String(Date.now());
      if (pulse) flash(dots[i]);
    }
  }

  function flash(dot) {
    dot.classList.remove('pulse');
    void dot.offsetWidth; // restart the animation
    dot.classList.add('pulse');
    setTimeout(function () { dot.classList.remove('pulse'); }, 1200);
  }

  // Dots inside a card (or the card's own dot) show "busy" while its request runs.
  // A dot may sit inside its card or beside it (sidebar header), so match both ways.
  function busy(elt, on) {
    if (!elt || !elt.querySelectorAll) return;
    var dots = document.querySelectorAll('.t-fresh');
    for (var i = 0; i < dots.length; i++) {
      var sel = dots[i].dataset.freshTarget;
      if (elt.contains(dots[i]) || (sel && elt.matches(sel))) dots[i].classList.toggle('busy', on);
    }
  }

  // A refresh swaps the card, and the dot with it: put keyboard focus back on
  // the new dot so Enter-to-refresh does not drop the user to the page top.
  var focusTarget = null;
  document.addEventListener('htmx:beforeSwap', function () {
    var a = document.activeElement;
    focusTarget = a && a.classList && a.classList.contains('t-fresh') ? a.dataset.freshTarget : null;
  });

  document.addEventListener('htmx:beforeRequest', function (e) { busy(e.detail.elt, true); });
  document.addEventListener('htmx:afterRequest', function (e) { busy(e.detail.elt, false); });
  document.addEventListener('htmx:afterSettle', function () {
    stampDots(true);
    connect();
    if (focusTarget && (!document.activeElement || document.activeElement === document.body)) {
      var nd = document.querySelector('.t-fresh[data-fresh-target="' + focusTarget + '"]');
      if (nd) nd.focus({ preventScroll: true });
    }
    focusTarget = null;
  });
  document.addEventListener('DOMContentLoaded', function () { stampDots(false); connect(); });

  // Click / Enter on a dot: refresh that card now.
  document.addEventListener('click', function (e) {
    var dot = e.target.closest && e.target.closest('.t-fresh');
    if (!dot) return;
    var wrap = dot.parentNode;
    // Touch: the first tap only opens the popover, the second one refreshes.
    if (window.matchMedia('(hover: none)').matches && !wrap.classList.contains('tip-open')) {
      wrap.classList.add('tip-open');
      updateTips();
      setTimeout(function () { wrap.classList.remove('tip-open'); }, 4000);
      return;
    }
    wrap.classList.remove('tip-open');
    var card = document.querySelector(dot.dataset.freshTarget || '');
    if (!card) return;
    dot.classList.add('busy');
    setTimeout(function () { dot.classList.remove('busy'); }, 8000); // never spin forever if nothing fired
    htmx.trigger(card, 'fresh-refresh');
  });
  // A tap anywhere else closes an open popover.
  document.addEventListener('click', function (e) {
    var open = document.querySelectorAll('.t-fresh-w.tip-open');
    for (var i = 0; i < open.length; i++) if (!open[i].contains(e.target)) open[i].classList.remove('tip-open');
  });
  document.addEventListener('focusin', updateTips);
  document.addEventListener('mouseover', updateTips);
  setInterval(updateTips, 1000);
})();

// Source row (task/views/source_panel.templ): the row and its edit form
// swap each other, so the focused button is destroyed on every step. Opening
// the form focuses the title; after save / cancel / clear focus returns to
// the EDIT (or + SOURCE) button; Esc inside the form cancels it.
document.addEventListener('htmx:afterSwap', function (e) {
  var old = e.detail.target;
  if (!old || old.id !== 'task-source') return;
  var now = document.getElementById('task-source');
  if (!now) return;
  var target = now.querySelector('input[name="title"]') || now.querySelector('button');
  if (target) target.focus();
});
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape') return;
  var f = e.target.closest && e.target.closest('.t-src-form');
  var cancel = f && f.querySelector('button[hx-get]');
  if (cancel) { e.preventDefault(); cancel.click(); }
});

// Device sign-in wait page: [data-countdown="<unix seconds>"] shows the time
// left as m:ss. The poll (every 2 s) is what actually ends the request; this
// is only the visible clock.
(function () {
  function tick() {
    var els = document.querySelectorAll('[data-countdown]');
    for (var i = 0; i < els.length; i++) {
      var left = Math.max(0, parseInt(els[i].getAttribute('data-countdown'), 10) - Math.floor(Date.now() / 1000));
      var s = left % 60;
      els[i].textContent = Math.floor(left / 60) + ':' + (s < 10 ? '0' : '') + s;
    }
  }
  setInterval(tick, 1000);
  document.addEventListener('DOMContentLoaded', tick);
  document.addEventListener('htmx:afterSettle', tick);
})();

// Body classes follow the page. A boosted navigation swaps only the body's
// children, so a class set by the page we left (the centred "card" layout of
// login/approve/error pages: flex, justify-center, pt-[12vh]) would stay on
// the dashboard and break its phone strip. Take the class from the response,
// and remember it per URL so Back/Forward (which restore a cached body
// without a response) get it too.
(function () {
  // sessionStorage, not a variable: a full reload between the visits (or
  // Safari's restore) starts a new script and would lose the map.
  var store = 'body-class:';
  function key() { return store + location.pathname + location.search; }
  function get() { try { return sessionStorage.getItem(key()); } catch (e) { return null; } }
  function remember() { try { sessionStorage.setItem(key(), document.body.className); } catch (e) { /* private mode */ } }
  function fromHTML(html) {
    var doc = new DOMParser().parseFromString(html, 'text/html');
    return doc.body && doc.body.className;
  }
  remember();
  document.addEventListener('htmx:beforeSwap', function (e) {
    var d = e.detail;
    if (d.target !== document.body || !d.serverResponse) return;
    var c = fromHTML(d.serverResponse);
    if (c) document.body.className = c;
  });
  // A Back/Forward restore settles (htmx:afterSettle) before
  // htmx:historyRestore, still with the class of the page we left; skip
  // remembering until the restore has put the right class back.
  var restoring = false;
  window.addEventListener('popstate', function () { restoring = true; });
  document.addEventListener('htmx:afterSettle', function () { if (!restoring) remember(); });
  // Back to a page htmx has no snapshot of: it fetches the page itself and
  // swaps it in without htmx:beforeSwap, so take the class from that response.
  document.addEventListener('htmx:historyCacheMissLoad', function (e) {
    var r = e.detail && e.detail.response;
    var c = r && fromHTML(r);
    if (c) document.body.className = c;
  });
  document.addEventListener('htmx:historyRestore', function () {
    restoring = false;
    var c = get();
    if (c) document.body.className = c;
  });
})();

// After a deploy, a tab opened earlier keeps the old <head> (app.css, app.js)
// across boosted navigation, so new markup shows without its styles. Every
// response carries X-App-Version (internal/apps/hub_version.go); when a
// boosted page comes from another build than this page load, load it fully.
(function () {
  var meta = document.querySelector('meta[name="app-version"]');
  var loaded = meta && meta.content;
  if (!loaded || loaded === 'unknown') return;
  document.addEventListener('htmx:beforeSwap', function (e) {
    if (!e.detail.boosted || !e.detail.xhr) return;
    var v = e.detail.xhr.getResponseHeader('X-App-Version');
    if (!v || v === loaded) return;
    e.detail.shouldSwap = false;
    var p = e.detail.pathInfo || {};
    window.location.assign(p.responsePath || p.finalRequestPath || p.requestPath || window.location.href);
  });
})();

// Task dates field (HERO-107): a click switches the card's date between
// absolute ("updated 21:55") and relative ("updated 12 min ago"). Data comes
// from data-* attributes only; the text is set with textContent.
(function () {
  function ago(iso) {
    var s = Math.max(0, Math.round((Date.now() - Date.parse(iso)) / 1000));
    if (s < 60) return 'just now';
    var m = Math.round(s / 60);
    if (m < 60) return m + ' min ago';
    var h = Math.round(m / 60);
    if (h < 48) return h + ' h ago';
    return Math.round(h / 24) + ' days ago';
  }
  document.addEventListener('click', function (e) {
    var el = e.target.closest && e.target.closest('[data-when-toggle]');
    if (!el) return;
    var rel = el.dataset.mode !== 'rel';
    el.dataset.mode = rel ? 'rel' : 'abs';
    el.setAttribute('aria-pressed', rel ? 'true' : 'false');
    el.textContent = rel ? el.dataset.prefix + ' ' + ago(el.dataset.ts) : el.dataset.abs;
  });
})();

// Create-task form (HERO-98): a screenshot pasted anywhere in the form (also
// into the description, e.g. on an iPhone) is added to its file input
// instead of being lost. Text pastes are untouched.
document.addEventListener('paste', function (e) {
  var form = e.target && e.target.closest && e.target.closest('form');
  var input = form && form.querySelector('input[type=file][data-paste-files]');
  if (!input || !e.clipboardData || typeof DataTransfer === 'undefined') return;
  var dt = new DataTransfer();
  var added = 0;
  for (var i = 0; i < input.files.length; i++) dt.items.add(input.files[i]);
  for (var j = 0; j < e.clipboardData.items.length; j++) {
    var it = e.clipboardData.items[j];
    if (it.kind !== 'file' || it.type.indexOf('image/') !== 0) continue;
    var f = it.getAsFile();
    if (!f) continue;
    var ext = (it.type.split('/')[1] || 'png').replace('jpeg', 'jpg');
    dt.items.add(new File([f], f.name && f.name !== 'image.png' ? f.name : 'screenshot-' + Date.now() + '.' + ext, { type: f.type }));
    added++;
  }
  if (!added) return;
  e.preventDefault();
  input.files = dt.files;
  renderPickedFiles(input);
});
// The hint under the picker lists what will be sent and flags files over
// the 5 MB limit before the form is submitted (iPhone photos often are).
function renderPickedFiles(input) {
  var hint = document.getElementById(input.getAttribute('aria-describedby'));
  if (!hint) return;
  // Pickers may set their own limits (the assistant: 4 files, 5 MB total);
  // the default is the task form's 5 MB per file.
  var maxFiles = +input.dataset.maxFiles || 0, maxTotal = +input.dataset.maxTotal || 0;
  var names = [], big = 0, total = 0;
  for (var i = 0; i < input.files.length; i++) {
    names.push(input.files[i].name);
    total += input.files[i].size;
    if (input.files[i].size > 5 * 1024 * 1024) big++;
  }
  var list = names.join(', ');
  if (list.length > 80) list = list.slice(0, 77) + '…';
  var warn = '';
  if (maxFiles && names.length > maxFiles) warn = ' · more than ' + maxFiles + ' files, will be refused';
  else if (maxTotal && total > maxTotal) warn = ' · over ' + Math.round(maxTotal / 1048576) + ' MB in total, will be refused';
  else if (!maxTotal && big) warn = ' · ' + big + ' over 5 MB, will be refused';
  hint.textContent = names.length
    ? names.length + ' attached: ' + list + (warn || (maxTotal ? '' : ' · max 5 MB each'))
    : (input.dataset.hint || 'photos, screenshots, docs · or paste a screenshot · max 5 MB each');
}
document.addEventListener('change', function (e) {
  if (e.target && e.target.matches && e.target.matches('input[type=file][data-paste-files]')) renderPickedFiles(e.target);
});

// "⎘ PASTE" next to the files picker (HERO-98): iOS Safari does not hand
// pasted images to a text field, so read the clipboard explicitly. Safari
// shows its own "Paste" callout for this; a denial shows in the hint.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-paste-clipboard]');
  if (!b) return;
  var input = document.getElementById(b.getAttribute('data-paste-clipboard'));
  var hint = input && document.getElementById(input.getAttribute('aria-describedby'));
  if (!input) return;
  if (!navigator.clipboard || !navigator.clipboard.read || typeof DataTransfer === 'undefined') {
    if (hint) hint.textContent = 'this browser cannot read images from the clipboard · use + FILE';
    return;
  }
  navigator.clipboard.read().then(function (items) {
    var jobs = [];
    items.forEach(function (item) {
      var type = item.types.find(function (t) { return t.indexOf('image/') === 0; });
      if (type) jobs.push(item.getType(type).then(function (blob) { return { blob: blob, type: type }; }));
    });
    return Promise.all(jobs);
  }).then(function (got) {
    if (!got.length) {
      if (hint) hint.textContent = 'no image on the clipboard · copy a screenshot first';
      return;
    }
    var dt = new DataTransfer();
    for (var i = 0; i < input.files.length; i++) dt.items.add(input.files[i]);
    got.forEach(function (g, n) {
      var ext = (g.type.split('/')[1] || 'png').replace('jpeg', 'jpg');
      dt.items.add(new File([g.blob], 'screenshot-' + Date.now() + (n ? '-' + n : '') + '.' + ext, { type: g.type }));
    });
    input.files = dt.files;
    renderPickedFiles(input);
  }).catch(function () {
    if (hint) hint.textContent = 'clipboard access was refused · use + FILE';
  });
});


// Copy button: <button data-copy-from="ID"> copies the text of element ID
// (e.g. the files-proxy enroll command on Profile, HERO-127) and says
// "copied" for 2 s. The text lives in the page, never in the script.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-copy-from]');
  if (!b) return;
  var src = document.getElementById(b.getAttribute('data-copy-from'));
  if (!src || !navigator.clipboard) return;
  navigator.clipboard.writeText(src.textContent.trim()).then(function () {
    var was = b.textContent;
    b.textContent = 'COPIED';
    setTimeout(function () { b.textContent = was; }, 2000);
  });
});

// Feedback dialog (HERO-134): any [data-dialog-open=ID] opens <dialog id=ID>
// as a modal; the page path goes into its hidden field; [data-dialog-close]
// and Esc close it. After a successful send the server triggers
// "feedback-sent": the form is cleared and the dialog closes shortly after.
document.addEventListener('click', function (e) {
  var o = e.target.closest && e.target.closest('[data-dialog-open]');
  if (o) {
    var d = document.getElementById(o.getAttribute('data-dialog-open'));
    if (!d || !d.showModal) return;
    var page = d.querySelector('[data-feedback-page]');
    if (page) page.value = location.pathname + location.search;
    var res = d.querySelector('#feedback-result');
    if (res) res.textContent = '';
    d.showModal();
    var ta = d.querySelector('textarea, [data-dialog-focus]');
    if (ta) { ta.focus(); if (ta.select && ta.hasAttribute('data-dialog-focus')) ta.select(); }
    return;
  }
  var c = e.target.closest && e.target.closest('[data-dialog-close]');
  if (c) { var dd = c.closest('dialog'); if (dd) dd.close(); return; }
  // A click on the dimmed page around the dialog lands on the <dialog>
  // itself (its panel is a child): close it. Typed text stays in the form.
  // Only when the press started there too, so selecting text in the field
  // and releasing outside does not close it.
  if (e.target.tagName === 'DIALOG' && e.target.open && window.iamDownOnBackdrop) e.target.close();
});
document.addEventListener('mousedown', function (e) {
  window.iamDownOnBackdrop = e.target.tagName === 'DIALOG';
});
document.body.addEventListener('feedback-sent', function () {
  var d = document.getElementById('feedback-dialog');
  if (!d) return;
  var f = d.querySelector('form');
  if (f) {
    f.reset();
    var fi = f.querySelector('input[type=file]');
    if (fi) renderPickedFiles(fi);
  }
  // Long enough for the "saved" line to be read (and announced).
  setTimeout(function () { if (d.open) d.close(); }, 3000);
});

// Dictation: [data-dictate=ID] appends speech to the field ID, using the
// browser's speech recognition (Chrome, Safari); hidden where there is none
// (the phone keyboard mic works in any field anyway).
(function () {
  var SR = window.SpeechRecognition || window.webkitSpeechRecognition;
  if (!SR) return;
  document.querySelectorAll('[data-dictate]').forEach(function (b) { b.hidden = false; });
  var rec = null;
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-dictate]');
    if (!b) return;
    if (rec) { rec.stop(); return; }
    var field = document.getElementById(b.getAttribute('data-dictate'));
    if (!field) return;
    rec = new SR();
    var langs = navigator.languages || [navigator.language || 'uk-UA'];
    rec.lang = langs.some(function (l) { return l.indexOf('uk') === 0; }) ? 'uk-UA' : langs[0];
    rec.interimResults = false;
    rec.continuous = true;
    rec.onresult = function (ev) {
      for (var i = ev.resultIndex; i < ev.results.length; i++) {
        if (ev.results[i].isFinal) {
          var t = ev.results[i][0].transcript.trim();
          field.value = field.value ? field.value.replace(/\s*$/, ' ') + t : t;
        }
      }
    };
    rec.onend = function () { rec = null; b.textContent = 'MIC'; };
    rec.start();
    b.textContent = '● STOP';
  });
})();

// HERO-145: "Run @prod checks" swaps the whole Scenarios panel; give the
// keyboard focus back to the new button so the user keeps their place.
document.addEventListener('htmx:afterSettle', function (e) {
  var el = e.detail && e.detail.requestConfig && e.detail.requestConfig.elt;
  if (!el || !el.closest || !el.closest('.t-scen-run')) return;
  var b = document.querySelector('#task-scenarios .t-scen-run button');
  if (b) b.focus();
});

// Scenarios page sheet (task/views/scenario_page_sheet.templ, HERO-239):
// tabs CHECK / HISTORY / SPEC switch on the client from data-* attributes,
// with the mnemonic keys c / h / s. The chosen tab is remembered across the
// page's own refreshes (a swap of #scen-split brings back the server's
// default tab), but not across a link to another scenario.
(function () {
  var chosen = null;
  function sheet() { return document.querySelector('[data-scen-sheet]'); }
  function show(name, remember) {
    var s = sheet();
    if (!s) return;
    if (!s.querySelector('[data-sheet-tab="' + name + '"]')) return;
    if (remember) chosen = name;
    s.querySelectorAll('[data-sheet-tab]').forEach(function (b) {
      var on = b.dataset.sheetTab === name;
      b.classList.toggle('t-stab-on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    s.querySelectorAll('[data-sheet-pane]').forEach(function (p) { p.hidden = p.dataset.sheetPane !== name; });
  }
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-sheet-tab]');
    if (b) show(b.dataset.sheetTab, true);
  });
  var keys = { c: 'check', h: 'history', s: 'spec' };
  document.addEventListener('keydown', function (e) {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    var t = e.target, tag = (t && t.tagName) || '';
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (t && t.isContentEditable)) return;
    if (keys[e.key] && sheet()) { e.preventDefault(); show(keys[e.key], true); }
  });
  // After a refresh of the same scenario put the tab the user was on back.
  // The sheet carries its scenario id so a new selection starts on the default.
  // A server tab other than the default (EDIT on a card asks for "spec")
  // is an explicit request and wins.
  var lastID = null;
  function idOf() { var s = sheet(); return s ? s.getAttribute('data-scen-id') : null; }
  document.addEventListener('DOMContentLoaded', function () { lastID = idOf(); });
  document.addEventListener('htmx:afterSettle', function () {
    var s = sheet();
    if (!s) { chosen = lastID = null; return; }
    var id = idOf();
    if (id !== lastID) { chosen = null; lastID = id; }
    else if (chosen && s.getAttribute('data-scen-tab') === 'check') show(chosen, false);
    else chosen = null;
  });
})();

// Scenarios page after a swap of #scen-split (HERO-239 UI review):
// - the run result goes to a status region outside the split, so a live
//   refresh right after does not wipe it before a screen reader reads it;
// - focus goes back to the run button after a run, or to the sheet heading
//   after a selection (focus otherwise falls to <body>);
// - when the sheet is stacked under the list (< 1280px) a selection scrolls
//   to it, or nothing would seem to happen;
// - the chosen sheet tab is kept in the URL (?tab=) for reloads and links.
(function () {
  var lastSel = null, keep = null;
  // A live refresh can swap the split right after an action: remember what
  // had focus inside it and put focus back on the same control afterwards.
  function describe(el) {
    if (!el || !el.closest || !el.closest('#scen-split')) return null;
    if (el.id) return '#' + el.id;
    if (el.closest('.t-sp-run')) return '.t-sp-run button';
    var card = el.closest('[id^="scen-S"]');
    if (card && el.name && el.value) return '#' + card.id + ' [name="' + el.name + '"][value="' + el.value + '"]';
    if (card) return '#' + card.id + ' .t-sp-name';
    if (el.dataset && el.dataset.sheetTab) return '[data-sheet-tab="' + el.dataset.sheetTab + '"]';
    return null;
  }
  document.addEventListener('htmx:beforeSwap', function (e) {
    if (e.detail && e.detail.target && e.detail.target.id === 'scen-split') {
      keep = describe(document.activeElement) || keep;
    }
  });
  document.addEventListener('htmx:afterSettle', function (e) {
    var split = document.getElementById('scen-split');
    // outerHTML swap: detail.target is the old, detached element with the same id
    if (!split || !e.detail || !e.detail.target || e.detail.target.id !== 'scen-split') return;
    var msg = split.querySelector('[data-run-result]');
    var ann = document.getElementById('scen-announce');
    if (ann && msg && msg.textContent.trim()) ann.textContent = msg.textContent.trim();
    var elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    var sheet = document.getElementById('sheet');
    var id = sheet ? sheet.getAttribute('data-scen-id') : null;
    if (elt && elt.closest && elt.closest('.t-sp-run')) {
      var b = split.querySelector('.t-sp-run button');
      if (b) b.focus();
      keep = '.t-sp-run button';
    } else if (elt === document.getElementById('scen-live') || (elt && elt.id === 'scen-live')) {
      var k = keep && document.querySelector(keep);
      if (k) k.focus({ preventScroll: true });
    } else if (elt && id !== lastSel) {
      var h = document.getElementById('sheet-h');
      if (h) { h.setAttribute('tabindex', '-1'); h.focus({ preventScroll: true }); }
      if (sheet && window.innerWidth < 1280) sheet.scrollIntoView({ block: 'start' });
    }
    lastSel = id;
  });
  document.addEventListener('DOMContentLoaded', function () {
    var s = document.getElementById('sheet');
    lastSel = s ? s.getAttribute('data-scen-id') : null;
  });
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-sheet-tab]');
    if (!b) return;
    try {
      var u = new URL(location.href);
      u.searchParams.set('tab', b.dataset.sheetTab);
      history.replaceState(history.state, '', u);
    } catch (_) { /* no URL support: the tab still switches */ }
  });
})();

// Cancel (HERO-242): every inline editor has a Cancel button with data-cancel.
// With hx-get it restores the view (htmx does that); inside a <details> editor
// (scenario edit) it resets the form and closes the details. Escape in a
// details editor does the same. mousedown is prevented so the editor's field
// keeps focus: otherwise its blur-saves handler would save before Cancel runs.
(function () {
  function closeEditor(el) {
    var d = el.closest('details');
    var f = el.closest('form');
    if (f) f.reset();
    if (d) {
      d.open = false;
      var s = d.querySelector('summary');
      if (s) s.focus();
    }
  }
  document.addEventListener('mousedown', function (e) {
    if (e.target.closest && e.target.closest('[data-cancel]')) e.preventDefault();
  });
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-cancel]');
    if (!b) return;
    var f = b.closest('form');
    if (f) f.querySelectorAll('[onblur]').forEach(function (i) { i.dataset.done = '1'; });
    if (!b.hasAttribute('hx-get')) closeEditor(b);
  });
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape' || !e.target.closest) return;
    var d = e.target.closest('details[open]');
    if (d && d.querySelector('form [data-cancel]') && d.contains(e.target) && e.target.tagName !== 'SUMMARY') {
      e.preventDefault();
      closeEditor(e.target);
    }
  });
  // Escape in the schedule (dates) editor clicks its Cancel, like the source form.
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape' || !e.target.closest) return;
    var f = e.target.closest('#gtd-panel form');
    var c = f && f.querySelector('[data-cancel][hx-get]');
    if (c) { e.preventDefault(); c.click(); }
  });
})();

// Buttons (HERO-240): the button that submitted a form shows the busy glyph
// (the X glass, terminal.css) while its request runs. htmx marks only the form
// with .htmx-request, and a verdict form has two buttons, so the pressed one is
// marked here. A button with its own hx-post gets .htmx-request and needs nothing.
(function () {
  var busyBtn = null;
  document.addEventListener('htmx:beforeRequest', function (e) {
    var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
    var b = ev && ev.submitter;
    if (b && b.classList && b.classList.contains('t-btn')) {
      busyBtn = b;
      b.setAttribute('aria-busy', 'true');
    }
  });
  document.addEventListener('htmx:afterRequest', function () {
    if (busyBtn) busyBtn.removeAttribute('aria-busy');
    busyBtn = null;
  });
})();

// Hold (HERO-240, docs/mockups/buttons.html) — phones only. A verdict button with
// data-hold: a tap gives the verdict at once (the normal submit, empty note); a
// hold of 500 ms (100 ms dead time, then the 400 ms sweep drawn by CSS) opens a
// dialog with a note and submits the same form with it. A move over 10 px is a
// scroll and cancels; letting go early springs back. All text is set with
// textContent; the note goes into the form's own field, never into markup.
(function () {
  var DEAD = 100, HOLD = 500, SLOP = 10;
  var phone = window.matchMedia('(max-width: 767px)');
  var st = null;        // the press in progress
  var swallow = null;   // the button whose click must be dropped after a hold

  function reset() {
    if (!st) return;
    clearTimeout(st.dead); clearTimeout(st.done);
    st.btn.classList.remove('t-holding');
    st = null;
  }

  document.addEventListener('pointerdown', function (e) {
    var b = e.target.closest && e.target.closest('.t-btn[data-hold]');
    if (!b || !phone.matches || b.disabled || e.button > 0) return;
    reset();
    st = { btn: b, x: e.clientX, y: e.clientY };
    st.dead = setTimeout(function () { b.classList.add('t-holding'); }, DEAD);
    st.done = setTimeout(function () {
      var btn = b; reset();
      swallow = btn;
      btn.classList.add('t-flash');
      setTimeout(function () { btn.classList.remove('t-flash'); }, 170);
      if (navigator.vibrate) navigator.vibrate(15);
      openDialog(btn);
    }, HOLD);
  });
  document.addEventListener('pointermove', function (e) {
    if (st && Math.hypot(e.clientX - st.x, e.clientY - st.y) > SLOP) reset();
  });
  ['pointerup', 'pointercancel'].forEach(function (t) { document.addEventListener(t, reset); });
  document.addEventListener('contextmenu', function (e) {
    if (e.target.closest && e.target.closest('.t-btn[data-hold]') && phone.matches) e.preventDefault();
  });
  // the click that follows a completed hold must not submit the verdict without the note
  document.addEventListener('click', function (e) {
    if (swallow && e.target.closest && e.target.closest('.t-btn[data-hold]') === swallow) {
      e.preventDefault(); e.stopImmediatePropagation();
    }
    swallow = null;
  }, true);

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text) n.textContent = text;
    return n;
  }

  function openDialog(btn) {
    var form = btn.form;
    if (!form) return;
    // never two dialogs (and two #t-hold-h) at once
    document.querySelectorAll('dialog.t-hold-dlg').forEach(function (d) { d.close(); d.remove(); });
    var note = form.querySelector('[name="note"]');
    var back = form.querySelector('[name="back"]');
    // the form's own fields are restored once the request is over: a failed
    // (422) request must not leave this hold's note or back flag in them for
    // the next plain tap
    var note0 = note ? note.value : '', back0 = back ? back.checked : false;
    var scen = note ? (note.getAttribute('aria-label') || '').replace(/^Verdict note for /, '') : '';
    var label = btn.textContent.trim();

    var dlg = el('dialog', 't-dialog t-hold-dlg');
    var panel = el('div', 't-panel');
    var head = el('div', 't-h');
    var h = el('span', '', label + (scen ? ' · ' + scen : ''));
    h.id = 't-hold-h';
    dlg.setAttribute('aria-labelledby', h.id);
    var x = el('button', 't-btn t-btn-sm', '×');
    x.type = 'button'; x.setAttribute('aria-label', 'Cancel');
    head.append(h, el('span', 'flex-1'), x);

    var body = el('div'); body.style.padding = '10px';
    var ta = el('textarea', 't-in');
    ta.rows = 4; ta.maxLength = 1000;
    ta.setAttribute('aria-label', 'Note');
    ta.placeholder = btn.dataset.hold === 'reject' ? 'what failed or still needs work…' : 'why accepted (optional)…';
    if (note) ta.value = note.value;
    body.append(ta);

    var cb = null;
    panel.append(head, body);
    // "back to in progress" belongs to a reject only
    if (back && btn.dataset.hold === 'reject') {
      var lb = el('label', 't-hold-back');
      cb = el('input'); cb.type = 'checkbox'; cb.checked = true;
      lb.append(cb, document.createTextNode('on reject: back to in progress, note as a comment'));
      panel.append(lb);
    }
    var act = el('div', 't-hold-act');
    var cancel = el('button', 't-btn', 'cancel'); cancel.type = 'button';
    var send = el('button', btn.className.replace(/\bt-(holding|flash)\b/g, '').trim(), label);
    send.type = 'button';
    act.append(cancel, send);
    panel.append(act);
    dlg.append(panel);
    document.body.append(dlg);

    function close() { swallow = null; dlg.close(); dlg.remove(); btn.focus({ preventScroll: true }); }
    x.addEventListener('click', close);
    cancel.addEventListener('click', close);
    dlg.addEventListener('click', function (e) { if (e.target === dlg) close(); }); // the backdrop
    dlg.addEventListener('cancel', function (e) { e.preventDefault(); close(); });
    send.addEventListener('click', function () {
      // the form's note is a one-line input, which drops a newline and glues
      // the words together: turn line breaks into spaces first
      if (note) note.value = ta.value.replace(/\s*\n\s*/g, ' ').trim();
      if (back) back.checked = !!cb && cb.checked;
      swallow = null;
      dlg.close(); dlg.remove();
      form.addEventListener('htmx:afterRequest', function () {
        if (note) note.value = note0;
        if (back) back.checked = back0;
      }, { once: true });
      form.requestSubmit(btn);
    });
    dlg.showModal();
    ta.focus();
  }
})();

// iamhero UI helpers for htmx 2. Kept in one file instead of inline hx-on
// attributes so the pages work under a strict CSP and htmx history restore.

// Keep keyboard focus on a task row's button after its own request swaps the row.
// Another swap that comes first may be an old list with a row that is gone already.
document.addEventListener('htmx:beforeRequest', function (e) {
  var el = e.detail.elt;
  if (el && el.dataset && el.dataset.rowAction) {
    var row = el.closest('[id^="row-"]');
    window.__iamheroFocus = row ? { elt: el, row: row.id, action: el.dataset.rowAction } : null;
  }
});
document.addEventListener('htmx:afterSwap', function (e) {
  var f = window.__iamheroFocus;
  if (!f || !e.detail.requestConfig || e.detail.requestConfig.elt !== f.elt) return;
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

// A link such as /projects/<id>#release names a place (data-anchor) whose card is
// loaded after the page: scroll to it again as it and the cards above it arrive,
// for a few seconds and only until the person scrolls or types.
document.addEventListener('DOMContentLoaded', function () {
  var place = location.hash.length > 1 && document.getElementById(location.hash.slice(1));
  if (!place || !place.hasAttribute('data-anchor')) return;
  var gone = ['wheel', 'touchstart', 'pointerdown', 'keydown'];
  function follow() { place.scrollIntoView({ block: 'start' }); }
  function stop() {
    document.removeEventListener('htmx:afterSettle', follow);
    gone.forEach(function (n) { window.removeEventListener(n, stop); });
  }
  document.addEventListener('htmx:afterSettle', follow);
  gone.forEach(function (n) { window.addEventListener(n, stop, { passive: true }); });
  setTimeout(stop, 5000);
  follow();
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
// Esc closes the column, g then c goes to Contexts. An open column follows the
// current row, so x and f always act on the task it shows. When x or f takes the
// row out of the list, the next one is current. The current row is
// kept by id, because completing or flagging swaps the row element.
var curRowID = null;
function listRows() { return Array.prototype.slice.call(document.querySelectorAll('tr[id^="row-"]')); }
function markCur(id, scroll) {
  curRowID = id;
  document.querySelectorAll('tr.t-cur').forEach(function (r) { r.classList.remove('t-cur'); });
  var row = id && document.getElementById(id);
  if (row) { row.classList.add('t-cur'); if (scroll) row.scrollIntoView({ block: 'nearest' }); }
}
// The settle step of a swap gives a row its class anew, so the mark comes after it.
document.addEventListener('htmx:afterSettle', function (e) {
  // The list was asked for after the answer and still has the row: it stays, and
  // what happens to it later is not this person's doing. Other parts of the page
  // that were read again say nothing about it.
  var xhr = e.detail.xhr, acted = actedRow && document.getElementById(actedRow.id);
  if (acted && xhr && xhr.iamSent >= actedRow.answered && e.target.contains(acted)) actedRow = null;
  // The answer was a question ("Close anyway"): nothing was done yet, and no list follows.
  else if (acted && actedRow.answered !== Infinity && acted.querySelector('.t-confirm-close')) actedRow = null;
  if (!curRowID) return;
  if (document.getElementById(curRowID)) markCur(curRowID, false); else curRowGone();
});
// When the current row leaves the list, the rows it had around it say where the
// list goes on. They are kept from the last swap that still found it.
var rowsBefore = { url: '', rows: [] };
document.addEventListener('htmx:beforeSwap', function () {
  var rows = listRows().map(function (r) { return { id: r.id, table: r.closest('table').getAttribute('aria-label') }; });
  if (rows.some(function (r) { return r.id === curRowID; })) rowsBefore = { url: location.href, rows: rows };
});
// rowBeside: the nearest row that is still there, after the lost one or before
// it; inTable looks only in the table the lost one was in.
function rowBeside(after, inTable) {
  var all = rowsBefore.rows, i = all.findIndex(function (r) { return r.id === curRowID; });
  if (i < 0 || rowsBefore.url !== location.href) return null;
  var near = (after ? all.slice(i + 1) : all.slice(0, i).reverse()).find(function (r) {
    return (!inTable || r.table === all[i].table) && document.getElementById(r.id);
  });
  return near ? near.id : null;
}
// actedRow is the row whose box, flag or other row button the person used last,
// until the list was read again: {id, check, at, answered}.
var actedRow = null;
document.addEventListener('click', function (e) {
  var btn = e.target.closest && e.target.closest('[data-row-action], [data-removes-row]');
  var row = btn && btn.closest('tr[id^="row-"]');
  if (row) actedRow = { id: row.id, check: btn.dataset.rowAction === 'check', at: performance.now(), answered: Infinity };
}, true);
function ofActedRow(e) {
  var row = actedRow && e.detail.elt && e.detail.elt.closest && e.detail.elt.closest('tr[id^="row-"]');
  return !!row && row.id === actedRow.id;
}
document.addEventListener('htmx:beforeRequest', function (e) { e.detail.xhr.iamSent = performance.now(); });
// Before the events of the answer ask for the list again.
document.addEventListener('htmx:beforeOnLoad', function (e) { if (ofActedRow(e)) actedRow.answered = performance.now(); });
['htmx:responseError', 'htmx:sendError'].forEach(function (name) {
  document.addEventListener(name, function (e) { if (ofActedRow(e)) actedRow = null; });
});
// justActed: the person acted on the row and the list was not read again yet. A
// list that does not come for 10 s ends it.
function justActed(id) { return !!actedRow && actedRow.id === id && performance.now() - actedRow.at < 10000; }
// curRowGone: the person completed or unflagged the current row, so the next one
// is current and an open column goes along. A row that somebody else took away
// moves nothing: the person may be reading the task, and the next x would act on
// one they did not choose. j and k go on from its place then.
function curRowGone() {
  if (!justActed(curRowID) || rowsBefore.url !== location.href) return;
  actedRow = null;
  var follow = peekOpen() && peekRowID === curRowID;
  if (follow && unsavedField()) return;
  var next = rowBeside(true, true) || rowBeside(false, true) || rowBeside(true) || rowBeside(false);
  if (next) {
    markCur(next, true);
    if (follow) followCur(false);
  } else if (!listRows().length) {
    var panel = document.querySelector('#t-detail [data-peek-task]');
    curRowID = null;
    if (follow) closePeek(panel ? panel.getAttribute('aria-label') + ' was the last one in this list' : '');
  }
}
document.addEventListener('htmx:afterSwap', function (e) {
  // A row action (x, f) changed the task whose panel is open in the detail
  // column: refresh the panel, or it keeps showing the old status.
  var t = e.detail.target;
  if (peekURL && t && t.id && t.id.indexOf('row-') === 0 && t.id === peekRowID) refreshPeek();
});
var gPending = false;
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if (document.querySelector('dialog[open]')) return; // the list behind a help sheet stays as it is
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
    if (keepUnsaved()) return;
    var n = e.key === 'j' ? Math.min(i + 1, rows.length - 1) : Math.max(i - 1, 0);
    markCur(cur ? rows[n].id : rowBeside(e.key === 'j') || rowBeside(e.key === 'k') || rows[0].id, true);
    if (peekOpen()) followCur(e.repeat);
  } else if (cur && (e.key === 'x' || e.key === 'f')) {
    e.preventDefault();
    // A held key would go through the list. Done takes the task out of the
    // column, and with it text that is not saved.
    if (e.repeat || (e.key === 'x' && peekRowID === curRowID && keepUnsaved())) return;
    // A second x before the list was read again would reopen the task.
    if (e.key === 'x' && justActed(cur.id) && actedRow.check) return;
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
var lastFocus = null; // the element itself: most buttons have no id
document.addEventListener('focusin', function (e) {
  lastFocus = e.target;
  // An editor that is swapped for its value names the button of that value.
  var editor = e.target.closest && e.target.closest('[data-focus-back]');
  lastFocusID = editor ? editor.dataset.focusBack : (e.target.id || null);
});
// A press outside the focused element means the person left it: no later swap
// may bring the focus back. A press on another control sets it anew (focusin).
document.addEventListener('mousedown', function (e) {
  var a = document.activeElement;
  if (a && a !== document.body && a.contains(e.target)) return;
  // Cancel of the editor that has the focus: the focus goes back to its value.
  var editor = e.target.closest && e.target.closest('[data-focus-back]');
  if (editor && editor.contains(a)) return;
  lastFocusID = null;
  lastFocus = null;
}, true);
// data-focus-next="<ids>" on a button that removes its row: from the keyboard the
// focus goes on to the same button of the next row, else of the one before, else
// to the first of these ids that is there. Buttons with the same ids are one list;
// data-row-action tells them apart where a row has several. A button that ends what
// another one began (Drop after its reason) names that one in data-focus-as. The
// places are noted when the request leaves: a push may take the row away before the
// answer comes. Never after a mouse press.
var pressedRemover = null; // pressed from the keyboard, its request has not left yet
var rowGoes = null; // { at: what had the focus, id: the button's, to: ids, nearest first, rest: how many of them are not buttons, elt, until }
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-focus-next], [data-focus-as]');
  // A click from the keyboard has detail 0; Enter in a field presses the button of its form.
  var typed = b && e.detail === 0 && lastFocus && (lastFocus === b || (b.form && b.form.contains(lastFocus)));
  pressedRemover = typed ? b : null;
}, true);
document.addEventListener('htmx:beforeRequest', function (e) {
  var b = pressedRemover, elt = e.detail.elt;
  if (!b || e.detail.requestConfig.verb === 'get' || !(elt === b || elt.contains(b))) return;
  pressedRemover = null;
  var as = document.getElementById(b.dataset.focusAs) || b;
  var ids = Array.prototype.filter.call(document.querySelectorAll('[data-focus-next]'), function (o) {
    return o.dataset.focusNext === as.dataset.focusNext && o.dataset.rowAction === as.dataset.rowAction;
  }).map(function (o) { return o.id; });
  var i = ids.indexOf(as.id), rest = (as.dataset.focusNext || '').split(' ');
  rowGoes = { at: lastFocus, id: as.id, to: ids.slice(i + 1).concat(ids.slice(0, i).reverse(), rest), rest: rest.length, elt: elt, until: Infinity };
});
document.addEventListener('htmx:afterRequest', function (e) {
  // detail.elt is the parent by now if the button went with its row.
  if (!rowGoes || e.detail.requestConfig.elt !== rowGoes.elt) return;
  if (!e.detail.successful) { rowGoes = null; return; }
  // The row may leave only when the list is read again. Later than this it is not the person's doing.
  rowGoes.until = performance.now() + 10000;
  // An empty answer settles nothing, so there was no htmx:afterSettle.
  focusNextRow();
});
// focusNextRow says whether it moved the focus.
function focusNextRow() {
  var r = rowGoes, a = document.activeElement;
  if (!r || !lastFocus || (a && a !== document.body) || document.getElementById(r.id)) return false;
  var mine = lastFocus === r.at || (lastFocus.id && (lastFocus.id === r.at.id || lastFocus.id === r.id));
  if (!mine || performance.now() > r.until) return false;
  var i = r.to.findIndex(function (id) { var o = document.getElementById(id); return o && o.getClientRects().length; });
  if (i < 0) return false;
  var el = document.getElementById(r.to[i]);
  // The heading of a list that is empty now may go a moment later: then the ids after it count.
  var left = r.to.slice(i + 1);
  rowGoes = left.length < r.rest ? { at: el, id: el.id, to: left, rest: left.length, elt: r.elt, until: r.until } : null;
  el.focus();
  return true;
}
document.addEventListener('htmx:afterSettle', function (e) {
  if (focusNextRow()) return;
  var a = document.activeElement;
  if (lastFocusID && (!a || a === document.body)) {
    // data-focus-for: where to go when that element is gone for good.
    var el = document.getElementById(lastFocusID) || document.querySelector('[data-focus-for="' + CSS.escape(lastFocusID) + '"]');
    if (el) {
      // A push puts the focus back without moving the page under the reader.
      var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
      el.focus({ preventScroll: !!ev && ev.target === document.body });
    }
  }
});

// Sidebar: hx-preserve keeps it across boosted page changes. It is
// fetched once per page load, only the variant that is visible (the sidebar
// from md up, the strip on phones); the numbers then come from the live stream
// ("counts" event, see below) and the current-page mark is set here, so a
// navigation or an action never re-requests it.
var sidebarBoxes = ['gtd-sidebar', 'gtd-strip'];
function loadSidebar() {
  sidebarBoxes.forEach(function (id) {
    var el = document.getElementById(id);
    if (!el || el.dataset.loaded || !el.getClientRects().length) return; // hidden variant: not now
    el.dataset.loaded = '1';
    htmx.trigger(el, 'sidebar-load');
  });
  if (sidebarBoxes.every(function (id) { var el = document.getElementById(id); return !el || el.dataset.loaded; })) {
    window.removeEventListener('resize', loadSidebar);
  }
}
window.addEventListener('load', function () { loadSidebar(); markCurrent(); });
window.addEventListener('resize', loadSidebar); // the other variant, once, if the window crosses the breakpoint

// The Access link also lights on the pages of its flows (mirrors layouts.accessPaths).
var accessPaths = ['/settings/access', '/settings/browsers', '/settings/hook-login', '/settings/tokens', '/approve'];
function markCurrent() {
  var path = location.pathname;
  for (var i = 0; i < accessPaths.length; i++) {
    if (path === accessPaths[i] || path.indexOf(accessPaths[i] + '/') === 0) { path = '/settings/access'; break; }
  }
  sidebarBoxes.forEach(function (id) {
    var box = document.getElementById(id);
    if (!box) return;
    // A plain link is current on its path; a link with a query (project,
    // context, questions) only when the page has the same path and the same
    // values for its parameters, as the server marks them. A project row is
    // also current on that project's own page.
    var here = new URLSearchParams(location.search);
    box.querySelectorAll('a[href^="/"]').forEach(function (a) {
      var u = new URL(a.getAttribute('href'), location.origin);
      var on = u.pathname === path;
      u.searchParams.forEach(function (v, k) { if (here.get(k) !== v) on = false; });
      var pid = a.getAttribute('data-project');
      if (pid && location.pathname === '/projects/' + pid) on = true;
      if (on) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    });
  });
}
document.addEventListener('htmx:pushedIntoHistory', markCurrent);
window.addEventListener('popstate', markCurrent);
// A fetched sidebar carries the mark of the page it was asked on; if the user moved on meanwhile, fix it.
// A swap replaces the links: the one that had focus gets it back (matched by href).
var sidebarFocusHref = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var a = document.activeElement;
  sidebarFocusHref = e.target && sidebarBoxes.indexOf(e.target.id) >= 0 && a && e.target.contains(a) && a.getAttribute ? a.getAttribute('href') : null;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!e.target || sidebarBoxes.indexOf(e.target.id) < 0) return;
  markCurrent();
  e.target.dataset.swapped = '1';
  delete e.target.dataset.reshaping;
  var stamp = e.target.querySelector('[data-counts-at]');
  e.target.dataset.countsAt = stamp ? stamp.getAttribute('data-counts-at') : '0';
  if (lastCounts && lastCounts.at > Number(e.target.dataset.countsAt)) applyCounts(lastCounts);
  if (sidebarFocusHref) {
    var back = [].slice.call(e.target.querySelectorAll('a[href]')).filter(function (a) { return a.getAttribute('href') === sidebarFocusHref; })[0];
    if (back) back.focus({ preventScroll: true });
    sidebarFocusHref = null;
  }
});
// A failed re-fetch must not freeze the rows: the next push may try again.
['htmx:responseError', 'htmx:sendError'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    if (e.target && sidebarBoxes.indexOf(e.target.id) >= 0) delete e.target.dataset.reshaping;
  });
});

// Badges named by a "counts" event; these ones turn red when above zero.
var alertCounts = { overdue: true, review: true, questions: true };
// Every set of numbers has a time ("at": when the server took them). A box
// keeps the stamp of what it shows (data-counts-at), takes only newer or
// equal numbers, and after a fetched sidebar is swapped in the newest push is
// applied again if it is newer than that HTML: a slow fetch never rolls the
// numbers back.
var lastCounts = null;
function applyCounts(counts) {
  if (counts.at && (!lastCounts || counts.at >= lastCounts.at)) lastCounts = counts;
  var sideTaken = false;
  sidebarBoxes.forEach(function (id) {
    var box = document.getElementById(id);
    if (!box) return;
    if (counts.at && counts.at < Number(box.dataset.countsAt || 0)) return; // this box shows newer numbers
    if (counts.at) box.dataset.countsAt = String(counts.at);
    if (id === 'gtd-sidebar') sideTaken = true;
    box.querySelectorAll('[data-count-key]').forEach(function (el) {
      var key = el.getAttribute('data-count-key');
      var n = counts[key];
      if (typeof n !== 'number') return;
      el.textContent = n;
      el.hidden = n === 0;
      if (alertCounts[key] && !el.hasAttribute('data-count-pad')) {
        el.classList.toggle('t-chip', n > 0);
        el.classList.toggle('t-s-red', n > 0);
      }
    });
  });
  if (sideTaken) applyRowCounts(counts);
  // The inbox page names the same number in its header, also while its list waits for an open form.
  var head = document.getElementById('inbox-count');
  if (head && lastCounts === counts && typeof counts.inbox === 'number') head.textContent = counts.inbox;
}

// Context counts and project progress ride in the same event. Rows are
// matched by key / project id; when the event's "shape" differs from the one
// the sidebar was drawn with, a context or project came or went, and the
// sidebar is fetched once (not on every change).
function applyRowCounts(counts) {
  var side = document.getElementById('gtd-sidebar');
  if (!side || !side.dataset.swapped) return; // the fetched sidebar is not in yet: the static first paint has no rows
  var drawn = side.querySelector('[data-shape]');
  if (counts.shape && drawn && drawn.getAttribute('data-shape') !== counts.shape) {
    if (!side.dataset.reshaping) { side.dataset.reshaping = '1'; htmx.trigger(side, 'sidebar-load'); }
    return;
  }
  side.querySelectorAll('[data-context]').forEach(function (row) {
    var n = counts.contexts && counts.contexts[row.getAttribute('data-context')];
    var el = row.querySelector('[data-context-count]');
    if (el && typeof n === 'number') el.textContent = n;
  });
  // A changed ranking moves rows (only then, and a focused row keeps focus);
  // a changed set of contexts is the shape check above.
  var order = counts.contextOrder || [];
  var rows = {};
  side.querySelectorAll('[data-context]').forEach(function (row) { rows[row.getAttribute('data-context')] = row; });
  var now = [].slice.call(side.querySelectorAll('[data-context]')).map(function (r) { return r.getAttribute('data-context'); });
  if (order.length === now.length && order.join('\n') !== now.join('\n')) {
    var focused = document.activeElement;
    var tail = rows[now[now.length - 1]].nextElementSibling; // the "+N more" link, if any
    order.forEach(function (key) {
      if (rows[key]) rows[key].parentNode.insertBefore(rows[key], tail);
    });
    if (focused && focused !== document.activeElement && side.contains(focused)) focused.focus({ preventScroll: true });
  }
  side.querySelectorAll('[data-project]').forEach(function (row) {
    var p = counts.projects && counts.projects[row.getAttribute('data-project')];
    if (!p) return;
    var open = row.querySelector('[data-project-open]');
    if (open) open.textContent = p.open;
    var pct = row.querySelector('[data-project-pct]');
    if (pct) pct.textContent = p.pct + '%';
    row.querySelectorAll('.t-seg i').forEach(function (seg, i) { seg.classList.toggle('on', i < p.segs); });
    row.setAttribute('aria-label', p.label);
  });
}

// Failed htmx requests (422 validation, 403, 404…): show the server's
// message (X-Error header, set by the hub error handler) at the top of
// the form that sent it, instead of failing silently. Cleared on the
// next successful request from that form.
// listErrors is the place for failures of a live list ([data-live-list]), above it:
// in the list the next refresh would take them away. A refresh and a button in a row
// have one each, so that a good refresh does not clear what a press was told.
document.addEventListener('htmx:beforeRequest', function (e) {
  var list = e.detail.elt.closest && e.detail.elt.closest('[data-live-list]');
  e.detail.requestConfig.liveList = list ? list.id : '';
});
function listErrors(cfg, make) {
  var list = cfg && cfg.liveList && document.getElementById(cfg.liveList);
  if (!list) return null;
  var kind = cfg.verb === 'get' ? 'refresh' : 'press';
  var at = list.parentElement.querySelector(':scope > [data-errors-of="' + kind + ' ' + list.id + '"]');
  if (at || !make) return at;
  at = document.createElement('div');
  at.dataset.errorsOf = kind + ' ' + list.id;
  list.before(at);
  return at;
}
document.addEventListener('htmx:responseError', function (e) {
  var xhr = e.detail.xhr;
  var raw = xhr.getResponseHeader('X-Error');
  var msg = raw ? decodeURIComponent(raw.replace(/\+/g, ' ')) : 'Request failed (' + xhr.status + ')';
  // A lazy block shows its failure in its own placeholder, not in a panel around it.
  var host = listErrors(e.detail.requestConfig, true) || errorHost(e.detail.elt) || (isLazyBlock(e.detail.elt) ? e.detail.elt : null) || (e.detail.elt.closest('form') || e.detail.elt.closest('.t-panel') || e.detail.elt);
  clearFieldError(host);
  // The message a form was drawn with (data-server-error) is about the try before.
  var drawn = (host.closest('#gtd-panel') || host).querySelector('[data-server-error]');
  if (drawn) drawn.remove();
  // The failure line of a lazy block (data-said) and that of something else in it are two lines.
  var box = host.querySelector(':scope > .t-form-error' + (isLazyBlock(e.detail.elt) ? '[data-said]' : ':not([data-said])'));
  var field = xhr.getResponseHeader('X-Error-Field');
  field = field && host.elements && host.elements.namedItem(field);
  if (field && field.id) {
    if (box) box.remove();
    showFieldError(field, msg);
    return;
  }
  // A poll or a push that failed: nobody asked for it, and somebody may be reading.
  var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
  var background = ev ? !ev.target || ev.target === document.body : /\bevery /.test(e.detail.elt.getAttribute('hx-trigger') || '');
  var line = background ? lineInView(host) : null;
  var lineTop = line && line.getBoundingClientRect().top;
  if (!box) {
    box = document.createElement('p');
    box.className = 't-form-error';
    box.setAttribute('role', 'alert');
    host.prepend(box);
  }
  if (isLazyBlock(e.detail.elt)) { sayLazyFailure(e.detail.elt, box, lazyPrefix(e.detail.elt) + msg); return; }
  box.textContent = msg;
  if (background) {
    // The message came in above the line being read: that line stays where it was.
    if (line) window.scrollBy(0, line.getBoundingClientRect().top - lineTop);
    return;
  }
  showFailure(host, box, e);
  // form[data-focus-error]: the message is about the choices made together, not
  // about one field, so the focus goes to it and Tab goes on to the first field.
  // Not when the person has typed on since the form was sent.
  var at = document.activeElement;
  var sent = (e.detail.requestConfig && e.detail.requestConfig.parameters) || {};
  var typing = at && at.form === host && at.type === 'text' && at.value !== sent[at.name];
  if (host.hasAttribute('data-focus-error') && !typing) {
    box.tabIndex = -1;
    box.focus({ preventScroll: true });
  }
});
// showFailure brings the message and the button for the next try into view: the
// message pushes the button down, and the form can sit above the screen. When
// both do not fit the message stays. Does nothing when all of it is visible.
function showFailure(host, box, e) {
  var fold = box.closest('details:not([open])');
  if (fold) fold.open = true; // folded while the request was on its way
  var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
  // The button that was pressed; a form can start with a hidden one that only takes Enter.
  var btn = (ev && ev.submitter) || (host.tagName === 'FORM' && host.querySelector('button:not([type="button"]):not([hidden])'));
  if (btn) btn.scrollIntoView({ block: 'nearest' });
  box.scrollIntoView({ block: 'nearest' });
}
// lineInView is what stands halfway down the screen in the column of host, when the top of host has
// left it upwards; null at the top of the page, where a message simply shows.
function lineInView(host) {
  var r = host.getBoundingClientRect();
  if (window.scrollY < 1 || r.top > 60) return null;
  return document.elementFromPoint(r.left + r.width / 2, window.innerHeight / 2);
}

// An error about one field (X-Error-Field) stands under it, and the field gets the
// focus: the person has just sent this form. The next answer to the form clears it.
function showFieldError(field, msg) {
  var box = document.createElement('p');
  box.className = 't-form-error t-field-error';
  box.id = field.id + '-error';
  box.setAttribute('role', 'alert');
  box.textContent = msg;
  field.after(box);
  field.setAttribute('aria-invalid', 'true');
  var hint = field.getAttribute('aria-describedby') || '';
  field.setAttribute('data-described', hint);
  field.setAttribute('aria-describedby', (box.id + ' ' + hint).trim());
  field.focus();
  // focus() leaves a field that is partly behind the sticky top bar where it is.
  if (field.matches('.t-in') && field.getBoundingClientRect().top < 96) field.scrollIntoView({ block: 'start' });
  box.scrollIntoView({ block: 'nearest' });
}
function clearFieldError(form) {
  form.querySelectorAll('.t-field-error').forEach(function (box) {
    var field = box.previousElementSibling;
    field.removeAttribute('aria-invalid');
    var hint = field.getAttribute('data-described');
    field.removeAttribute('data-described');
    if (hint) field.setAttribute('aria-describedby', hint); else field.removeAttribute('aria-describedby');
    box.remove();
  });
}
// "Saved" ([data-until-edited]) is about what was sent: it goes when the form is edited.
document.addEventListener('input', function (e) {
  var said = e.target.form && e.target.form.querySelector('[data-until-edited]');
  if (said) said.remove();
});

// errorHost is the place a block sets aside for its failure line
// (data-error-host): a table body cannot hold a paragraph of its own.
function errorHost(elt) { return elt.querySelector ? elt.querySelector('[data-error-host]') : null; }

// A lazy block is a placeholder that fetches itself on load (hx-get with
// hx-trigger "load", or "intersect", "toggle" or "open-detail" when it is opened first). When that fetch fails (429, 5xx, network) htmx swaps
// nothing, so the page would look complete with the block missing: say so,
// and give a RETRY that asks for the block again (handlers.js).
function isLazyBlock(elt) {
  if (errorHost(elt)) return true; // it reads itself again, so it can RETRY at any time
  var trig = elt.getAttribute && elt.getAttribute('hx-trigger');
  return !!trig && elt.hasAttribute('hx-get') && /(^|[\s,])(load|intersect|toggle|open-detail)([\s,[]|$)/.test(trig);
}
// lazyPrefix names the block that failed, from its id ("task-tier" -> "tier"),
// so two failure lines on one page do not read the same.
function lazyPrefix(elt) {
  if (elt.hasAttribute && elt.hasAttribute('data-lazy-fail')) return elt.getAttribute('data-lazy-fail') + ': ';
  if (!isLazyBlock(elt) || !elt.id) return '';
  return "Couldn't load " + elt.id.replace(/^task-/, '').replace(/-/g, ' ') + ': ';
}
// sayLazyFailure writes the failure line with its RETRY. A push asks for a failed
// block again (handlers.js), so the line may be written many times while somebody
// works elsewhere: only a RETRY the person pressed scrolls, and the same text is
// left alone, or a screen reader would say it again. "try again in N seconds" is
// the same text with any N.
function sayLazyFailure(elt, box, text) {
  var pressed = elt.hasAttribute('data-lazy-retrying');
  var said = text.replace(/ in \d+ seconds?/, '');
  if (!pressed && box.dataset.said === said) return;
  var focused = box.contains(document.activeElement);
  box.dataset.said = said;
  box.textContent = text;
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 't-btn t-btn-sm';
  btn.setAttribute('data-lazy-retry', '');
  btn.textContent = 'RETRY';
  box.append(' ', btn);
  // A retry that failed again puts the line back: keep the keyboard where it was.
  elt.removeAttribute('data-lazy-retrying');
  if (pressed || focused) btn.focus({ preventScroll: true });
  if (pressed) box.scrollIntoView({ block: 'nearest' });
}
// No answer at all (offline, connection reset, timeout): there is no
// response to read a message from.
['htmx:sendError', 'htmx:timeout'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var elt = e.detail.elt;
    // form[data-say-unsent]: an answer that matters must not fail silently.
    var form = elt.closest && elt.closest('form[data-say-unsent]');
    // Neither must a press in a row of a live list: it is said above the list.
    var cfg = e.detail.requestConfig, get = !cfg || cfg.verb === 'get';
    var press = !get && !form ? listErrors(cfg, true) : null;
    if (!isLazyBlock(elt) && !form && !press) return;
    var host = press || errorHost(elt) || elt;
    var box = host.querySelector(':scope > .t-form-error' + (form || press ? '' : '[data-said]'));
    if (!box) {
      box = document.createElement('p');
      box.className = 't-form-error';
      box.setAttribute('role', 'alert');
      host.prepend(box);
    }
    if (form || press) {
      box.textContent = get ? 'No answer from the server: try again.' : 'No answer from the server. This may not have been sent: try again.';
      showFailure(host, box, e);
      return;
    }
    sayLazyFailure(elt, box, (lazyPrefix(elt) || "Couldn't load this block: ") + 'no answer from the server.');
  });
});
// A refused Nudge or Release explains why the row's state is not what the
// owner saw. The Sessions list refreshes itself every 30 s and would swap that
// message away unread, so a refresh (a GET) carries each row's error over to
// the same form in the new list. When the row is no longer stuck its form is
// gone and so is the message; the owner's next try on the form clears it.
var sessionErrors = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  var verb = e.detail.requestConfig && e.detail.requestConfig.verb;
  if (!t || t.id !== 'sessions-list' || verb !== 'get') return;
  sessionErrors = {};
  t.querySelectorAll('.t-stuck-acts form').forEach(function (f) {
    var box = f.querySelector(':scope > .t-form-error');
    if (box && f.getAttribute('hx-post')) sessionErrors[f.getAttribute('hx-post')] = box.textContent;
  });
});
document.addEventListener('htmx:afterSettle', function () {
  if (!sessionErrors) return;
  var errs = sessionErrors;
  sessionErrors = null;
  var list = document.getElementById('sessions-list');
  if (!list) return;
  list.querySelectorAll('.t-stuck-acts form').forEach(function (f) {
    var msg = errs[f.getAttribute('hx-post')];
    if (!msg || f.querySelector(':scope > .t-form-error')) return;
    var box = document.createElement('p');
    box.className = 't-form-error';
    box.setAttribute('role', 'alert');
    box.textContent = msg;
    f.prepend(box);
  });
});
document.addEventListener('htmx:afterRequest', function (e) {
  var elt = e.detail.elt;
  if (!e.detail.successful || (elt.matches && elt.matches('[data-reset-on-success]'))) {
    // The form stays, but the pressed button was off during the request and lost the focus: give it back.
    var pressed = document.activeElement === document.body && ((lastFocusID && document.getElementById(lastFocusID)) || lastFocus);
    if (pressed && elt.contains(pressed)) pressed.focus({ preventScroll: true });
  }
  if (!e.detail.successful) return;
  var said = listErrors(e.detail.requestConfig, false);
  if (said) said.remove();
  // A line that waits for a result asks again by itself, and "not yet" is a
  // 204 that swaps nothing: its earlier failure and RETRY are over.
  var lazy = isLazyBlock(elt);
  if (lazy) elt.removeAttribute('data-lazy-retrying');
  var host = lazy ? errorHost(elt) || elt : elt.closest && elt.closest('form');
  var box = host && host.querySelector(':scope > .t-form-error');
  if (box) box.remove();
  if (host) clearFieldError(host);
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
    // Where the focus goes when a row left or lost its Confirm: data-focus-next.
    if (elt.matches('[data-focus-next]') || elt.querySelector('[data-focus-next]')) return;
    var t = document.getElementById('task-links');
    var s = t && t.querySelector('button[data-toggle="link-add"], .t-link-add > summary');
    if (s) s.focus();
  }
});

// Show/hide toggles: a button[data-toggle=ID] shows or hides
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

// Clickable rows: a click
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
var peekTimer = null; // a held j or k: the column loads when the row stops
var peekSlow = null; // the answer takes long: the column says so
// forgetPeek: no task is open or on its way.
function forgetPeek() {
  clearTimeout(peekTimer);
  clearTimeout(peekSlow);
  peekURL = peekRowID = null;
}
// closePeek puts the "pick a row" line back, or says in its place why the
// column closed by itself.
function closePeek(why) {
  forgetPeek();
  var box = document.getElementById('t-detail');
  var empty = document.getElementById('t-detail-empty');
  if (!box || !empty) return;
  box.replaceChildren(empty.content.cloneNode(true));
  if (why) box.querySelector('[data-peek-hint]').textContent = why;
  document.getElementById('t-detail-said').textContent = why || '';
}
// peekOpen: the column shows a task or is loading one. A page that Back brought
// from the history has the column but not the URL.
function peekOpen() {
  var box = document.getElementById('t-detail');
  return !!box && (!!peekURL || !!box.querySelector('[data-peek-close]'));
}
function followCur(held) {
  clearTimeout(peekTimer);
  peekTimer = setTimeout(function () {
    if (!peekRow(document.getElementById(curRowID))) closePeek(); // the window is too narrow for it now
  }, held ? 150 : 0);
}
// refreshPeek shows what x or f changed. The parts of the panel refresh
// themselves, so an editor that is open there keeps its text.
function refreshPeek() {
  var id = peekRowID.slice(4); // row-<id>
  if (document.querySelector('#t-detail [data-peek-task="' + CSS.escape(id) + '"]')) {
    ['task-changed-', 'task-panel-schedule-'].forEach(function (name) { htmx.trigger(document.body, name + id); });
  } else {
    htmx.ajax('GET', peekURL, { target: '#t-detail', swap: 'innerHTML' }); // still on its way, maybe with the old values
  }
}
// keepUnsaved: text typed in the column and not saved would be lost with the
// next task. The row stays and the field gets the focus. A field that is being
// saved right now, or a column the window has no room for, does not hold it.
function unsavedField() {
  var box = document.getElementById('t-detail');
  var field = peekOpen() && box.getClientRects().length ? window.iamUnsaved(box) : null;
  return field && !field.form.classList.contains('htmx-request') ? field : null;
}
function keepUnsaved() {
  var field = unsavedField();
  if (!field) return false;
  for (var d = field.closest('details'); d; d = d.parentElement.closest('details')) d.open = true;
  field.focus();
  return true;
}
function isPeek(e) { return !!e.detail.target && e.detail.target.id === 't-detail'; }
// The answer for a task that is not the wanted one any more (the column was
// closed or moved on meanwhile) is dropped.
document.addEventListener('htmx:beforeSwap', function (e) {
  if (isPeek(e) && e.detail.pathInfo.requestPath !== peekURL) e.detail.shouldSwap = false;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!isPeek(e)) return;
  clearTimeout(peekSlow);
  var said = document.getElementById('t-detail-said');
  var panel = e.detail.target.querySelector('[data-peek-task]');
  if (said && panel) said.textContent = panel.getAttribute('aria-label');
});
// A task that did not load, or was deleted, leaves no other one in the column:
// x and f would act on a task it does not show.
['htmx:responseError', 'htmx:sendError'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var gone = e.detail.elt && e.detail.elt.id === 'peek-head' && e.detail.xhr && e.detail.xhr.status === 404;
    if (gone) closePeek(document.querySelector('#t-detail [data-peek-task]').getAttribute('aria-label') + ' was not found, it may be deleted');
    else if (isPeek(e) && e.detail.pathInfo.requestPath === peekURL) closePeek();
  });
});
document.addEventListener('htmx:pushedIntoHistory', forgetPeek);
// Back and Forward bring a page as it was left: the current row and the open
// task are read from it.
document.addEventListener('htmx:historyRestore', function () {
  var panel = document.querySelector('#t-detail [data-peek-task]');
  var row = panel && document.getElementById('row-' + panel.dataset.peekTask);
  var cur = document.querySelector('tr.t-cur');
  curRowID = row ? row.id : cur ? cur.id : null;
  forgetPeek();
  if (row) { peekURL = row.dataset.peek; peekRowID = row.id; }
  else if (document.querySelector('#t-detail [data-peek-close]')) closePeek();
  markCur(curRowID, false);
});
function peekRow(row) {
  var box = document.getElementById('t-detail');
  if (!row || !box || !wideQuery.matches || !row.dataset.peek) return false;
  clearTimeout(peekTimer);
  markCur(row.id, false);
  peekURL = row.dataset.peek; peekRowID = row.id;
  clearTimeout(peekSlow);
  peekSlow = setTimeout(function () {
    var wait = document.getElementById('t-detail-wait');
    if (wait) box.replaceChildren(wait.content.cloneNode(true));
  }, 150);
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

async function attachmentUploadError(response, fallback) {
  var problem = await response.json().catch(function () { return null; });
  var reason = problem && problem.error && problem.error.message;
  return new Error(typeof reason === 'string' && reason ? reason : fallback);
}

// Uploads run one after another. Any swap (another upload, a delete) replaces
// the Attachments panel, so each step looks it up again; it is null when the
// person has moved to another page.
var uploadQueue = Promise.resolve();
var uploadsWaiting = 0;
var uploadNow = null; // {url, text} of the step the panel shows
var uploadErrors = []; // {url, text, shown} of the refused files, by page

function attachmentPanel(url) {
  var panel = document.getElementById('task-attachments');
  return panel && panel.getAttribute('data-attach-url') === url ? panel : null;
}

// uploadStep says in the panel, and to a screen reader, what happens to a
// file; an empty text removes the line.
function uploadStep(url, text) {
  uploadNow = text ? { url: url, text: text } : null;
  drawUploadStep(url);
  var st = attachmentPanel(url) && document.getElementById('att-status');
  if (st) st.textContent = text;
}

// drawUploadStep puts the line of the running step into the panel, also into
// one that was just swapped in.
function drawUploadStep(url) {
  var panel = attachmentPanel(url);
  if (!panel) return;
  var line = panel.querySelector(':scope > [data-att-step]');
  if (!uploadNow || uploadNow.url !== url) {
    if (line) line.remove();
    return;
  }
  if (!line) {
    line = panel.insertBefore(document.createElement('p'), panel.children[1] || null);
    line.className = 't-empty px-3 py-2 break-all';
    line.setAttribute('data-att-step', '');
  }
  line.textContent = uploadNow.text + (uploadsWaiting > 1 ? ' · more uploads waiting: ' + (uploadsWaiting - 1) : '');
}

// showUploadErrors lists the refused files. The box is its own element: an
// error of another request in the panel (a delete, a preview) neither
// overwrites nor clears it.
function showUploadErrors(url) {
  var panel = attachmentPanel(url);
  if (!panel) return;
  var box = panel.querySelector(':scope > [data-att-errors]');
  if (box) box.remove();
  var mine = uploadErrors.filter(function (e) { return e.url === url; });
  if (!mine.length) return;
  box = panel.insertBefore(document.createElement('div'), panel.children[1] || null);
  box.setAttribute('data-att-errors', '');
  var alert = box.appendChild(document.createElement('p'));
  alert.className = 't-form-error';
  // Said once: a box put back after a swap is not news to a screen reader.
  if (mine.some(function (e) { return !e.shown; })) alert.setAttribute('role', 'alert');
  mine.forEach(function (e) {
    e.shown = true;
    var line = alert.appendChild(document.createElement('span'));
    line.className = 'block';
    line.textContent = e.text;
  });
}

// restoreUploads runs after every swap: a panel that came with it (a delete
// may answer long after the uploads ended) gets the running step and the
// refusals back. Refusals the person has seen and left behind are dropped.
function restoreUploads() {
  uploadErrors = uploadErrors.filter(function (e) { return !e.shown || attachmentPanel(e.url); });
  var panel = document.getElementById('task-attachments');
  if (!panel) return;
  var url = panel.getAttribute('data-attach-url');
  if (!panel.querySelector(':scope > [data-att-errors]')) showUploadErrors(url);
  drawUploadStep(url);
}

// The page kept for Back must not hold a step or a refusal of its moment:
// what is still true is put back when the page is shown again.
document.addEventListener('htmx:beforeHistorySave', function () {
  document.querySelectorAll('[data-att-step], [data-att-errors]').forEach(function (n) { n.remove(); });
});
document.addEventListener('htmx:historyRestore', restoreUploads);

// refreshAttachmentPanel reads the list again; false when it could not.
async function refreshAttachmentPanel(url) {
  var response = await fetch(url, { headers: { 'HX-Request': 'true' } }).catch(function () { return null; });
  if (!response || !response.ok) return false;
  var html = await response.text().catch(function () { return ''; });
  if (!html) return false;
  var panel = attachmentPanel(url);
  if (!panel) return true;
  panel.outerHTML = html;
  htmx.process(document.getElementById('task-attachments'));
  return true;
}

// uploadFetch is fetch with words for a lost connection.
function uploadFetch(url, options, lost) {
  return fetch(url, options).catch(function () { throw new Error(lost); });
}

// sendDirect sends one file past the hub and waits for its check. say gets the
// step, unsure is the text for a connection lost when the file may have arrived.
// It throws the reason of a refusal and returns null when the storage did not
// take the file.
async function sendDirect(prepareURL, file, say, unsure) {
  var offline = 'no connection to the server; try again';
  say('uploading');
  var prepared = await uploadFetch(prepareURL, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
    body: JSON.stringify({ name: file.name || 'image.png', size: file.size })
  }, offline);
  if (!prepared.ok) throw await attachmentUploadError(prepared, 'the upload could not be prepared; try again');
  var job = await prepared.json();
  // A bucket without CORS can reject the browser's PUT. Without completing
  // the staged link, the waiter only expires its object. The link is good for
  // 2 minutes, so a PUT that hangs longer is given up.
  var sent = await fetch(job.put_url, { method: 'PUT', body: file, credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: AbortSignal.timeout(115000) })
    .catch(function () { return null; });
  if (!sent || !sent.ok) return null;
  var complete = await uploadFetch(job.complete_url, { method: 'POST' }, unsure);
  if (!complete.ok) throw new Error('the check of the file could not be started; try again');
  say('checking');
  var status = await complete.json();
  var deadline = Date.now() + 120000;
  while (status.state === 'pending' && Date.now() < deadline) {
    await new Promise(function (finish) { setTimeout(finish, 800); });
    var res = await uploadFetch(job.status_url, { cache: 'no-store' }, unsure);
    if (!res.ok) throw new Error(unsure);
    status = await res.json();
  }
  if (status.state !== 'ready') throw new Error(status.error || unsure);
  return job;
}

// sendAttachment uploads one file to the Attachments panel; it throws the reason.
async function sendAttachment(url, file, named) {
  // The server may have the file already: another try would add it twice.
  var unsure = 'the connection was lost; reload the page to see if the file was added';
  var job = await sendDirect(url + '/direct', file, function (step) { uploadStep(url, step + ' ' + named + '…'); }, unsure);
  if (job) return;
  var body = new FormData();
  body.append('file', file, file.name || 'image.png');
  var fallback = await uploadFetch(url, { method: 'POST', body: body, headers: { 'Accept': 'application/json' } }, unsure);
  if (!fallback.ok) throw await attachmentUploadError(fallback, 'the upload failed; try again');
}

// holdFiles sends the files of a form ahead of it (input[data-hold-url]). It
// returns the tokens for the form's "upload" fields. A file that was refused or
// that the storage did not take is thrown with its name: the form is not sent,
// and what was sent before that file is not sent again on the next try.
var heldFiles = new WeakMap(); // File -> {token, at}
async function holdFiles(input) {
  var hint = document.getElementById(input.getAttribute('aria-describedby'));
  var same = function (files) {
    return files.length === input.files.length && files.every(function (f, i) { return f === input.files[i]; });
  };
  window.addEventListener('beforeunload', warnBeforeLeaving);
  try {
    var files, out;
    do { // again when a file was added or taken out meanwhile
      files = Array.from(input.files);
      out = await holdEach(input, files, hint);
    } while (!same(files));
    files.forEach(function (f) { heldFiles.delete(f); }); // a token is good for one form
    return out;
  } finally {
    window.removeEventListener('beforeunload', warnBeforeLeaving);
    renderPickedFiles(input);
  }
}
async function holdEach(input, files, hint) {
  var max = +input.dataset.maxFiles || 0, maxTotal = +input.dataset.maxTotal || 0;
  if (max && files.length > max) throw new Error('attach at most ' + max + ' files');
  if (maxTotal && files.reduce(function (n, f) { return n + f.size; }, 0) > maxTotal) {
    throw new Error('the files must be ' + Math.round(maxTotal / 1048576) + ' MB or smaller in total');
  }
  var tokens = [];
  for (var i = 0; i < files.length; i++) {
    var file = files[i];
    if (!file.size) throw new Error(file.name + ' was not attached: the file is empty');
    var held = heldFiles.get(file);
    // The server keeps a file for 30 minutes.
    if (!held || Date.now() - held.at > 20 * 60000) {
      var job = await holdOne(input, file, file.name + (files.length > 1 ? ' (' + (i + 1) + ' of ' + files.length + ')' : ''), hint);
      held = { token: job.token, at: Date.now() };
      heldFiles.set(file, held);
    }
    tokens.push(held.token);
  }
  return tokens;
}
function holdOne(input, file, named, hint) {
  var say = function (step) { if (hint) hint.textContent = step + ' ' + named + '…'; };
  return sendDirect(input.dataset.holdUrl, file, say, 'the file could not be checked; try again')
    .then(function (job) {
      if (!job) throw new Error('it did not reach the file storage; try again, or clear the files to go on without them');
      return job;
    })
    .catch(function (err) { throw new Error(file.name + ' was not attached: ' + err.message); });
}

async function uploadFiles(url, files) {
  var added = 0;
  for (var i = 0; i < files.length; i++) {
    var name = files[i].name || 'image';
    try {
      await sendAttachment(url, files[i], name + (files.length > 1 ? ' (' + (i + 1) + ' of ' + files.length + ')' : ''));
      added++;
    } catch (err) {
      uploadErrors.push({ url: url, text: name + ': ' + err.message });
    }
  }
  var panel = attachmentPanel(url);
  var hadFocus = !!panel && panel.contains(document.activeElement);
  uploadStep(url, '');
  if (added && !await refreshAttachmentPanel(url)) {
    uploadErrors.push({ url: url, text: 'The file was added, but the list could not be loaded. Reload the page to see it.' });
  }
  showUploadErrors(url);
  panel = attachmentPanel(url);
  if (!panel) return;
  var st = document.getElementById('att-status');
  if (st && added) st.textContent = added > 1 ? added + ' files added' : 'File added';
  // Focus was in the replaced panel: keep it there, and leave the page where it is.
  if (hadFocus && !panel.contains(document.activeElement)) panel.querySelector('input[type="file"]').focus({ preventScroll: true });
}

// A reload or a closed tab would cut the running upload and drop the ones
// behind it without a word: the browser asks first.
function warnBeforeLeaving(e) { e.preventDefault(); }

function uploadAttachmentsDirect(url, files) {
  if (uploadsWaiting === 0) {
    uploadErrors = uploadErrors.filter(function (e) { return e.url !== url; });
    showUploadErrors(url);
  }
  if (uploadsWaiting === 0) window.addEventListener('beforeunload', warnBeforeLeaving);
  uploadsWaiting++;
  if (uploadNow) drawUploadStep(uploadNow.url);
  uploadQueue = uploadQueue.then(function () { return uploadFiles(url, files); })
    .catch(function () { // nothing may stop the uploads behind this one
      uploadStep(url, '');
      uploadErrors.push({ url: url, text: 'Something went wrong. Reload the page to see which files were added.' });
      showUploadErrors(url);
    })
    .finally(function () {
      uploadsWaiting--;
      if (uploadsWaiting === 0) window.removeEventListener('beforeunload', warnBeforeLeaving);
    });
  return uploadQueue;
}
document.addEventListener('change', function (e) {
  var input = e.target;
  if (!input.matches('input[type="file"][data-att-status]')) return;
  var panel = input.closest('[data-attach-direct]');
  if (!panel || !input.files.length) return;
  e.stopImmediatePropagation();
  var files = Array.from(input.files);
  input.value = '';
  uploadAttachmentsDirect(panel.getAttribute('data-attach-url'), files);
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
  if (panel.hasAttribute('data-attach-direct')) { uploadAttachmentsDirect(url, files); return; }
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
// happened to screen readers. When the control that had focus is gone with the
// old panel, focus goes to its heading; a field the person moved to keeps it.
function attachmentsSwapped(msg, removed) {
  var st = document.getElementById('att-status');
  if (st) st.textContent = msg;
  if (removed) return; // data-focus-next
  var h = document.getElementById('att-h');
  if (h && (!document.activeElement || document.activeElement === document.body)) h.focus({ preventScroll: true });
}
document.addEventListener('htmx:afterSwap', function (e) {
  var src = e.detail.requestConfig && e.detail.requestConfig.elt;
  var msg = src && src.getAttribute && src.getAttribute('data-att-status');
  if (msg && e.detail.successful !== false) attachmentsSwapped(msg, src.hasAttribute('data-focus-next'));
  restoreUploads();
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
  sendTurn(form);
}, true);
// sendTurn sends the message of the form. Files go to the storage first; then it
// runs again with what holdFiles returned.
function sendTurn(form, held) {
  var panel = form.closest('#assistant');
  var url = panel.getAttribute('data-assistant-url');
  var log = panel.querySelector('.t-asst-log');
  var box = form.querySelector('textarea');
  var text = box.value.trim();
  var picker = form.querySelector('input[type=file]');
  var nfiles = picker ? picker.files.length : 0;
  var btn = form.querySelector('button[type=submit]');
  if (!text && !nfiles) {
    if (held) unlockButton(btn); // the files were cleared while they were sent
    return;
  }
  if (nfiles && picker.dataset.holdUrl && !held) {
    if (form.dataset.holding) return; // ⌘↵ while the files are on their way
    form.dataset.holding = '1';
    btn.disabled = true;
    log.querySelectorAll('[data-hold-error]').forEach(function (n) { n.remove(); });
    holdFiles(picker).then(function (got) {
      if (!form.isConnected) return; // the person is on another page
      if (form.dataset.left) { delete form.dataset.left; unlockButton(btn); return; }
      sendTurn(form, got);
    }, function (err) {
      // Nothing was sent: the message and the files are still in the form.
      var li = document.createElement('li');
      li.className = 't-asst-err';
      li.setAttribute('role', 'alert');
      li.setAttribute('data-hold-error', '');
      li.textContent = err.message;
      log.appendChild(li);
      log.scrollTop = log.scrollHeight;
      delete form.dataset.left;
      unlockButton(btn);
    }).finally(function () { delete form.dataset.holding; });
    return;
  }
  var body = new FormData(form); // message + files
  if (held) {
    body.delete('file');
    held.forEach(function (t) { body.append('upload', t); });
  }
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
      // What was typed while the answer streamed is the next message: it
      // survives the re-render (a failed send puts the refused one back).
      var typing = document.querySelector('#assistant textarea');
      var typed = typing ? typing.value : '';
      htmx.ajax('GET', url, { target: '#assistant', swap: 'outerHTML' }).then(function () {
        var t = document.querySelector('#assistant textarea');
        if (t) { t.value = failed ? draft : typed; t.focus(); }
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
}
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
  var box = e.target.closest && e.target.closest('[data-assistant-form] textarea, textarea[data-send-keys]');
  if (box && (e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); box.form.requestSubmit(); }
});

// The run log tail follows the newest line like `tail -f`, unless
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
  roomLogView = old ? { top: old.scrollTop, atEnd: old.scrollHeight - old.scrollTop - old.clientHeight < 4, focused: document.activeElement === old } : null;
});
document.addEventListener('htmx:load', function (e) {
  var logs = e.target && e.target.querySelectorAll ? e.target.querySelectorAll('.t-roomlog') : [];
  for (var i = 0; i < logs.length; i++) {
    logs[i].scrollTop = roomLogView && !roomLogView.atEnd ? roomLogView.top : logs[i].scrollHeight;
    if (roomLogView && roomLogView.focused) logs[i].focus({ preventScroll: true });
  }
  if (logs.length) roomLogView = null;
});

// ---------------------------------------------------------------------------
// Live updates
//
// One EventSource per tab (/events/stream, opened where the dashboard layout
// renders [data-live-stream]). The server only says "something changed":
//   gtd-changed            -> body event "gtd-changed" (sidebar, lists, ...)
//   task-changed  <id>     -> body event "task-changed-<id>"
//   agent-activity <id>    -> body event "agent-activity-<id>"
//   run-changed <id>       -> body event "run-changed-<id>"
//   run-log <id>           -> body event "run-log-<id>" (new run output)
//   feedback-changed       -> body event "feedback-changed" (feedback page)
//   room-line <ROOM>      -> body event "room-line-<ROOM>" (a line said in a room, e.g. DEMO-12)
//   wal-entry <KEY>       -> body event "wal-entry-<KEY>" (an entry appended to a project's WAL, e.g. HERO)
//   project-changed <id>  -> body events "projects-changed" (the list) and "project-changed-<id>"
//   settings-list <name>  -> body event "settings-list-<name>" (a list of the settings: runners, tokens, ...)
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
      window.iamAskFailed(name);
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

  // A late backfill can put an older identity into the saved window.
  // If HTMX had no such row to preserve, rebuild once from a full snapshot.
  document.addEventListener('htmx:afterSettle', function (e) {
    var panel = e.detail.elt;
    if (!panel || panel.id !== 'runner-session') return;
    var dot = document.querySelector('.t-fresh[data-fresh-target="#runner-session"]');
    if (dot) {
      dot.dataset.seen = String(Date.now());
      flash(dot);
    }
    if (!panel.querySelector('li[hx-preserve]:empty')) return;
    panel.removeAttribute('hx-vals');
    htmx.trigger(panel, 'fresh-refresh');
  });

  // checkTenant: the stream belongs to the tenant the person works in now. A page
  // drawn for another one (they were removed from it, or switched in another
  // tab) shows old data, and what they add would go to the wrong place: it is
  // loaded anew. Text that is not saved stays on the screen, with a notice.
  // drawn is the tenant of the full page load: the switcher row lives as long.
  var drawn = '';
  function checkTenant(now) {
    if (!drawn || !/^[0-9a-f]{24}$/.test(now) || drawn === now) return;
    var to = /^\/settings\//.test(location.pathname) ? location.pathname : '/today';
    if (!window.iamUnsaved(document, true)) { location.assign(to); return; }
    if (document.getElementById('tenant-moved')) return;
    var bar = document.createElement('div');
    bar.id = 'tenant-moved';
    bar.className = 't-fbar';
    bar.setAttribute('role', 'alert');
    var text = document.createElement('b');
    text.className = 'min-w-0 whitespace-normal break-words py-1 leading-tight';
    text.textContent = 'You no longer work in the tenant of this page. Do not save here: copy your unsaved text, then reload.';
    var go = document.createElement('button');
    go.type = 'button';
    go.addEventListener('click', function () { location.assign(to); });
    go.className = 't-chip t-s-out ml-auto';
    go.textContent = 'RELOAD';
    bar.append(text, go);
    document.body.prepend(bar);
  }

  // A boosted link or Back can bring a page of another tenant into this one,
  // whose switcher row and stream stay: it is loaded whole.
  function checkSwapped() {
    var mark = document.querySelector('[data-live-stream]');
    if (drawn && mark && mark.dataset.liveStream !== drawn) location.reload();
  }
  document.addEventListener('htmx:afterSettle', checkSwapped);
  document.addEventListener('htmx:historyRestore', checkSwapped);

  function connect() {
    if (es || !document.querySelector('[data-live-stream]')) return;
    drawn = drawn || document.querySelector('[data-live-stream]').dataset.liveStream;
    // When the page was asked for, by the server's clock: a date that passes before the stream opens is told then.
    var since = document.querySelector('[data-live-stream]').dataset.liveSince || '';
    var source = new EventSource('/events/stream?since=' + encodeURIComponent(since));
    es = source;
    source.addEventListener('ping', function () { lastBeat = Date.now(); });
    source.addEventListener('tenant', function (e) { checkTenant((e.data || '').trim()); });
    source.onopen = function () {
      lastBeat = Date.now();
      var recovered = wasUp === false && window.iamStreamOff === true;
      wasUp = true;
      setState(true);
      // Close the snapshot-to-subscription race, including the first open.
      if (document.getElementById('runner-session')) emit('session-open');
      emit('settings-test-ready'); // heard only by a line that waits for a result
      // Anything may have changed while the stream was down: refresh the cards once.
      if (recovered) { emit('gtd-changed'); emit('task-changed'); emit('run-changed'); emit('feedback-changed'); emit('task-panel'); emit('room-line'); emit('wal-entry'); emit('spend-changed'); emit('tiers-changed'); emit('release-changed'); emit('orchestrator-changed'); emit('routes-changed'); emit('scan-changed'); emit('project-changed'); emit('projects-changed'); emit('settings-list'); }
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
    source.addEventListener('counts', function (e) {
      try { applyCounts(JSON.parse(e.data)); } catch (err) { /* a bad frame keeps the old numbers */ }
    });
    listen(source, 'gtd-changed', '');
    listen(source, 'task-changed', 'task-changed');
    listen(source, 'agent-activity', 'agent-activity');
    listen(source, 'run-changed', 'run-changed');
    listen(source, 'session-changed', 'session-changed');
    listen(source, 'run-log', 'run-log');
    listen(source, 'spend-changed', 'spend-changed'); // the spend chart of a project
    listen(source, 'tiers-changed', 'tiers-changed'); // the tier cards of a project and its tasks
    listen(source, 'release-changed', 'release-changed'); // the release card of a project
    listen(source, 'orchestrator-changed', 'orchestrator-changed'); // the orchestrator card of a project
    listen(source, 'routes-changed', 'routes-changed'); // the repos and folders of a project
    listen(source, 'scan-changed', 'scan-changed'); // the security scan card of a project
    // Data is the project's id, or empty when one appeared or went away.
    source.addEventListener('project-changed', function (e) {
      var id = (e.data || '').trim();
      emit('projects-changed');
      if (/^[0-9a-f]{24}$/.test(id)) emit('project-changed-' + id);
    });
    listen(source, 'feedback-changed', ''); // the feedback page
    source.addEventListener('settings-list', function (e) {
      var name = (e.data || '').trim();
      if (/^[a-z]{1,20}$/.test(name)) emit('settings-list-' + name);
    });
    // Data is a room name such as DEMO or DEMO-12; anything else never becomes an event name.
    // The pattern mirrors pkg/taskkey (project key, then an optional task number).
    source.addEventListener('room-line', function (e) {
      var name = (e.data || '').trim();
      if (/^[A-Z]{1,10}(?:[2-9]|[1-9][0-9]|100|X)?(-[1-9][0-9]{0,8})?$/.test(name)) emit('room-line-' + name);
    });
    // Data is a project key such as HERO; anything else never becomes an event name.
    source.addEventListener('wal-entry', function (e) {
      var key = (e.data || '').trim();
      if (/^[A-Z]{1,10}(?:[2-9]|[1-9][0-9]|100|X)?$/.test(key)) emit('wal-entry-' + key);
    });
    // Data is the 24-hex key of a search query whose meaning ranking is stored.
    source.addEventListener('search-ready', function (e) {
      var key = (e.data || '').trim();
      if (/^[0-9a-f]{24}$/.test(key)) emit('search-ready-' + key);
    });
    source.addEventListener('settings-test-ready', function (e) {
      var key = (e.data || '').trim();
      if (/^[0-9a-f]{24}$/.test(key)) emit('settings-test-ready-' + key);
    });
    // Data is "<24-hex id> <panel>"; both parts are checked before they go into an event name.
    source.addEventListener('task-panel', function (e) {
      var m = /^([0-9a-f]{24}) ([a-z]{1,20})$/.exec((e.data || '').trim());
      if (m) emit('task-panel-' + m[2] + '-' + m[1]);
    });
  }

  // iamBusy(sel): true while someone works in a form inside sel (focus in
  // it, or a field changed and not yet saved). Live cards put it in their
  // hx-trigger filter so a push never replaces what is being typed.
  window.iamBusy = function (sel) {
    var root = document.querySelector(sel);
    if (!root) return false;
    // A form that stays after it was sent has the focus back on its button: nobody types there.
    var form = root.querySelector('form:focus-within');
    if (form && !(form.matches('[data-reset-on-success]') && document.activeElement.type === 'submit')) return true;
    // Unsent text of a session that ended has no form around it.
    if (root.querySelector('[data-draft-holder]:focus-within')) return true;
    // An open help sheet (a modal dialog inside the card) must not be swapped away while it is read.
    if (root.querySelector('dialog[open]')) return true;
    // An opened disclosure the owner is reading or about to fill (data-busy-open).
    if (root.querySelector('details[open][data-busy-open]')) return true;
    return !!window.iamUnsaved(root);
  };
  // iamUnsaved(root): the first field of a form inside root that was changed
  // and not saved, or null. withHidden also counts text left in a hidden form,
  // for a caller about to throw the page away.
  window.iamUnsaved = function (root, withHidden) {
    var fields = root.querySelectorAll('form input, form textarea, form select');
    for (var i = 0; i < fields.length; i++) {
      var f = fields[i];
      // A form hidden with Esc still holds its text, but nobody is typing in it.
      if (f.closest('[hidden]')) {
        if (withHidden && (f.tagName === 'TEXTAREA' || f.type === 'text' || f.type === 'url') && f.value.trim() && f.value !== f.defaultValue) return f;
        continue;
      }
      if (f.tagName === 'SELECT') {
        var opts = Array.prototype.slice.call(f.options);
        // With no option marked as chosen the browser shows the first one that can be.
        var first = opts.some(function (o) { return o.defaultSelected; }) || f.multiple ? null : opts.find(function (o) { return !o.disabled; });
        if (opts.some(function (o) { return o.selected !== (o.defaultSelected || o === first); })) return f;
      } else if (f.type === 'checkbox' || f.type === 'radio') {
        if (f.checked !== f.defaultChecked) return f;
      } else if (f.type !== 'hidden' && f.value !== f.defaultValue) return f;
    }
    return null;
  };

  // /contexts: after a save, merge or delete the server names where focus
  // goes and what to say in the panel's status line.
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
      if (elt.contains(dots[i]) || (sel && (elt.matches(sel) || partOf(elt, sel)))) dots[i].classList.toggle('busy', on);
    }
  }

  // A part of a card that refreshes alone (data-fresh-part names the card)
  // moves the card's dot, which stays in place, so it is stamped here.
  function partOf(elt, sel) { return elt.dataset && elt.dataset.freshPart === sel; }
  document.addEventListener('htmx:afterRequest', function (e) {
    // The swapped-out part is no longer detail.elt here, but still the target.
    var t = e.detail.target;
    var part = e.detail.successful && t && t.dataset && t.dataset.freshPart;
    if (!part) return;
    document.querySelectorAll('.t-fresh').forEach(function (dot) {
      if (dot.dataset.freshTarget !== part) return;
      dot.dataset.seen = String(Date.now());
      if (Date.now() - bootAt >= 1500) flash(dot);
    });
  });
  // An opened list stays open when its part is drawn again.
  document.addEventListener('htmx:beforeSwap', function (e) {
    var t = e.detail.target;
    if (t && t.dataset && t.dataset.freshPart && t.querySelector('details[open]')) {
      e.detail.serverResponse = e.detail.serverResponse.replace('<details', '<details open');
    }
  });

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
// the EDIT (or + SOURCE) button; Esc inside the form cancels it. A refresh
// the row started itself (a push, the first load) leaves focus alone, except
// that a button of the row which held focus gets it back on the new button.
var sourceHeldFocus = false;
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  if (!t || t.id !== 'task-source') return;
  sourceHeldFocus = t.contains(document.activeElement);
});
document.addEventListener('htmx:afterSwap', function (e) {
  var old = e.detail.target;
  if (!old || old.id !== 'task-source') return;
  var held = sourceHeldFocus;
  sourceHeldFocus = false;
  var now = document.getElementById('task-source');
  if (!now) return;
  // A step the person took inside the row (EDIT, SAVE, CANCEL, CLEAR) moves
  // focus. The row's own refresh must never take the cursor from a field the
  // owner is typing in elsewhere on the page.
  var from = e.detail.requestConfig && e.detail.requestConfig.elt;
  var own = !from || from.id === 'task-source';
  if (own && !held) return;
  var target = own ? now.querySelector('button') : (now.querySelector('input[name="title"]') || now.querySelector('button'));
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
  // The query of an invite link is a credential: it is not kept.
  function key() { return store + location.pathname + (location.pathname === '/invite' ? '' : location.search); }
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

// Task dates field: a click switches the card's date between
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

// Create-task form: a screenshot pasted anywhere in the form (also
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
// A form with input[data-hold-url] sends its picked files to the storage first
// and then goes out with their tokens. A refused file stops it: nothing is
// created and everything typed stays.
document.addEventListener('htmx:confirm', function (e) {
  var form = e.detail.elt;
  // A click that would swap away a form whose files are on their way asks first.
  var ev = e.detail.triggeringEvent, holding = document.querySelector('form[data-holding]');
  if (holding && ev && ev.type === 'click' && e.detail.target && e.detail.target.contains(holding) &&
    !holding.dataset.left) {
    if (!window.confirm('Files are still being sent. Leave without sending?')) { e.preventDefault(); return; }
    holding.dataset.left = '1';
  }
  var input = form.tagName === 'FORM' && form.querySelector('input[type=file][data-hold-url]');
  if (!input || !input.files.length) return;
  e.preventDefault();
  if (form.dataset.holding) return;
  form.dataset.holding = '1';
  var btn = form.querySelector('button[type=submit]');
  btn.disabled = true;
  var old = form.querySelector(':scope > .t-form-error');
  if (old) old.remove();
  function release() {
    delete form.dataset.holding;
    delete form.dataset.left;
    renderPickedFiles(input);
    unlockButton(btn);
  }
  holdFiles(input).then(function (tokens) {
    if (!form.isConnected) return;
    // The person chose to leave, or emptied a required field meanwhile: htmx
    // would not send the form then and would not say so.
    if (form.dataset.left || !form.reportValidity()) { release(); return; }
    var fields = tokens.map(function (t) {
      var f = document.createElement('input');
      f.type = 'hidden'; f.name = 'upload'; f.value = t;
      return form.appendChild(f);
    });
    // htmx reads the form at once, so it is as before for a next try.
    var picked = input.files;
    input.files = new DataTransfer().files;
    // Locked until the answer, or a second press makes a second task.
    form.addEventListener('htmx:afterRequest', function done(a) {
      if (a.detail.elt !== form) return;
      form.removeEventListener('htmx:afterRequest', done);
      if (a.detail.successful) return; // the page moves on
      release();
    });
    e.detail.issueRequest(true);
    input.files = picked;
    var hint = document.getElementById(input.getAttribute('aria-describedby'));
    if (hint) hint.textContent = 'files sent, saving…';
    fields.forEach(function (f) { f.remove(); });
  }).catch(function (err) {
    release();
    var box = document.createElement('p');
    box.className = 't-form-error';
    box.setAttribute('role', 'alert');
    box.textContent = err.message;
    form.prepend(box);
    showFailure(form, box, e);
  });
});
// unlockButton turns a button on again and gives it back the focus it lost.
function unlockButton(btn) {
  btn.disabled = false;
  if (!document.activeElement || document.activeElement === document.body) btn.focus({ preventScroll: true });
}
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-clear-files]');
  var input = b && document.getElementById(b.getAttribute('data-clear-files'));
  if (!input) return;
  input.value = '';
  input.focus({ preventScroll: true });
  renderPickedFiles(input);
});
// The hint under the picker lists what will be sent and flags files over
// the 5 MB limit before the form is submitted (iPhone photos often are).
function renderPickedFiles(input) {
  var hint = document.getElementById(input.getAttribute('aria-describedby'));
  if (!hint) return;
  var clear = document.querySelector('[data-clear-files="' + input.id + '"]');
  if (clear) clear.hidden = !input.files.length;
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

// "⎘ PASTE" next to the files picker: iOS Safari does not hand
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
// (e.g. the files-proxy enroll command on Profile) and says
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

// Feedback dialog: any [data-dialog-open=ID] opens <dialog id=ID>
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
    o.focus(); // Safari does not focus a clicked button, and closing gives the focus back to what had it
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

// "Run @prod checks" swaps the whole Scenarios panel; give the
// keyboard focus back to the new button so the user keeps their place.
document.addEventListener('htmx:afterSettle', function (e) {
  var el = e.detail && e.detail.requestConfig && e.detail.requestConfig.elt;
  if (!el || !el.closest || !el.closest('.t-scen-run')) return;
  var b = document.querySelector('#task-scenarios .t-scen-run button');
  if (b) b.focus();
});

// Scenarios page sheet (task/views/scenario_page_sheet.templ):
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

// Scenarios page after a swap of #scen-split:
// - the run result goes to a status region outside the split, so a live
//   refresh right after does not wipe it before a screen reader reads it;
// - focus goes back to the run button after a run, to the pressed button of the
//   card after a verdict, or to the sheet heading after a selection (focus
//   otherwise falls to <body>);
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
  // Accept and Reject are off during the request, so the pressed one has lost the focus.
  // lastFocus is elsewhere when the person has moved on since. A reject that
  // sends the task back loads the whole page anew and does not come here.
  function focusAfterVerdict(form, ev) {
    var a = document.activeElement;
    if (!lastFocus || !form.contains(lastFocus) || (a && a !== document.body)) return;
    var card = document.getElementById(form.closest('.t-sp-card').id);
    var pressed = ev && ev.submitter && card && card.querySelector('.t-scen-judge [value="' + ev.submitter.value + '"]');
    if (pressed) pressed.focus({ preventScroll: true });
  }
  document.addEventListener('htmx:beforeSwap', function (e) {
    if (e.detail && e.detail.target && e.detail.target.id === 'scen-split') {
      keep = describe(document.activeElement);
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
    } else if (elt && elt.matches && elt.matches('.t-scen-judge')) {
      focusAfterVerdict(elt, e.detail.requestConfig.triggeringEvent);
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

// Cancel: every inline editor has a Cancel button with data-cancel.
// With hx-get it restores the view (htmx does that); inside a <details> editor
// (scenario edit) it resets the form and closes the details. Escape in a
// details editor does the same. mousedown is prevented so the editor's field
// keeps focus: otherwise its blur-saves handler would save before Cancel runs
// (Safari does not focus a pressed button, so there it looks like leaving).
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
    if (!b.hasAttribute('hx-get')) closeEditor(b); // handlers.js keeps the closed editor from saving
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

// Buttons: the button that submitted a form shows the busy glyph
// (the X glass, terminal.css) while its request runs. htmx marks only the form
// with .htmx-request, and a verdict form has two buttons, so the pressed one is
// marked here. A button with its own hx-post gets .htmx-request and needs nothing.
(function () {
  // Each request frees its own button: two forms may be sending at once.
  function submitter(e) {
    var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
    var b = ev && ev.submitter;
    return b && b.classList && b.classList.contains('t-btn') ? b : null;
  }
  document.addEventListener('htmx:beforeRequest', function (e) {
    var b = submitter(e);
    if (b) b.setAttribute('aria-busy', 'true');
  });
  document.addEventListener('htmx:afterRequest', function (e) {
    var b = submitter(e);
    if (b) b.removeAttribute('aria-busy');
  });
})();

// Hold (docs/mockups/buttons.html) — phones only. A verdict button with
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
    if (note) ta.value = form.holdDraft || note.value;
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
      form.addEventListener('htmx:afterRequest', function (e) {
        form.holdDraft = e.detail.successful ? '' : ta.value; // refused: the next hold shows it again
        if (note) note.value = note0;
        if (back) back.checked = back0;
      }, { once: true });
      form.requestSubmit(btn);
    });
    dlg.showModal();
    ta.focus();
  }
})();

// Delegated event handlers that replace inline onclick / onchange / hx-on
// attributes and hx-trigger filter expressions. The hub sends a CSP without
// 'unsafe-inline' and 'unsafe-eval' for scripts, so markup carries data-*
// attributes only and the behaviour lives here (loaded with defer from the
// layout). Every handler is delegated from document, so it also works for
// fragments swapped in by htmx.

// --- keyboard on inline editors ---------------------------------------------
// Attributes on the element that has focus (or an ancestor):
//   data-key-escape="cancel"   Escape re-fetches data-cancel-url into
//                              data-cancel-target (a selector, or "closest:li")
//   data-key-escape="leave"    Escape navigates to data-cancel-url (a page
//                              editor such as the project Goals PRD form),
//                              asking first if the form has unsaved edits
//   data-key-enter="submit"    Enter submits the form
//   data-key-enter="trigger:<event>"  Enter fires <event> on the element
//   data-key-mod-enter="submit|click-submit"  Cmd/Ctrl+Enter submits the form
//                              (click-submit: clicks its submit button)
//   data-key-done              mark data-done first, so the blur handler
//                              (data-blur-submit) does not submit a second time
document.addEventListener('keydown', function (e) {
  var el = e.target.closest && e.target.closest('[data-key-escape],[data-key-enter],[data-key-mod-enter]');
  if (!el) return;
  var done = function () { if (el.hasAttribute('data-key-done')) el.dataset.done = '1'; };
  var form = el.tagName === 'FORM' ? el : el.form;
  var mod = e.metaKey || e.ctrlKey;

  if (e.key === 'Escape' && el.dataset.keyEscape === 'cancel') {
    e.preventDefault();
    done();
    var t = el.dataset.cancelTarget || '';
    var target = t.indexOf('closest:') === 0 ? el.closest(t.slice(8)) : t;
    htmx.ajax('GET', el.dataset.cancelUrl, { target: target, swap: 'outerHTML' });
    return;
  }
  if (e.key === 'Escape' && el.dataset.keyEscape === 'leave') {
    e.preventDefault();
    // Only same-site paths: the URL comes from markup, but never follow
    // anything that is not a local path.
    var url = el.dataset.cancelUrl || '';
    if (url.charAt(0) !== '/' || url.charAt(1) === '/') return;
    // Leaving throws the edits away: ask first when any field of the form
    // differs from what the page loaded.
    var dirty = false;
    if (form) {
      Array.prototype.forEach.call(form.elements, function (f) {
        if ((f.tagName === 'TEXTAREA' || f.type === 'text') && f.value !== f.defaultValue) dirty = true;
      });
    }
    if (dirty && !window.confirm('Discard your changes?')) return;
    window.location.href = url;
    return;
  }
  if (e.key !== 'Enter') return;
  if (mod && el.dataset.keyModEnter && form) {
    e.preventDefault();
    done();
    if (el.dataset.keyModEnter === 'click-submit') {
      var btn = form.querySelector('[type=submit]');
      if (btn) btn.click();
    } else {
      form.requestSubmit();
    }
    return;
  }
  var enter = el.dataset.keyEnter;
  if (!enter) return;
  if (enter === 'submit' && form) {
    e.preventDefault();
    done();
    form.requestSubmit();
  } else if (enter.indexOf('trigger:') === 0) {
    e.preventDefault();
    htmx.trigger(el, enter.slice(8));
  }
});

// Leaving a field saves it, unless Enter or Escape already handled it.
document.addEventListener('focusout', function (e) {
  var el = e.target;
  if (!el.matches || !el.matches('[data-blur-submit]') || el.dataset.done || !el.form) return;
  el.dataset.done = '1';
  el.form.requestSubmit();
});

// The run line's login warnings: show the ones of the selected login. With no
// login picked ("" = each machine's default) a warning belongs to one machine
// (data-login-machine): all of them show while "any machine" is chosen, only
// that machine's once a machine is.
//
// The login picker offers only the chosen machine's logins (a login belongs to
// a machine, and the start is pinned to it); a pick of another machine is
// reset to "default". One polite live region (#task-runs-login-live) repeats
// the visible warning for screen readers when it changes; it never takes
// focus, and stays empty on first load so nothing is announced unasked.
function showLoginWarnings(quiet) {
  var login = document.getElementById('task-runs-profile');
  var machine = document.getElementById('task-runs-runner');
  var m = machine ? machine.value : '';
  if (login) {
    // Options of other machines are taken out of the select, not hidden:
    // Safari ignores hidden on an option and would only grey them.
    if (!login.allOptions) {
      login.allOptions = Array.prototype.slice.call(login.options);
      login.allOptions.forEach(function (o) { o.dataset.loginFull = o.textContent; });
    }
    var cur = login.value;
    var keep = login.allOptions.filter(function (o) {
      return !(m !== '' && o.dataset.loginMachine && o.dataset.loginMachine !== m);
    });
    while (login.firstChild) login.removeChild(login.firstChild);
    keep.forEach(function (o) {
      o.disabled = false;
      o.hidden = false;
      // With a machine chosen the machine name is dropped from the label.
      o.textContent = m !== '' && o.dataset.loginShort ? o.dataset.loginShort : o.dataset.loginFull;
      login.appendChild(o);
    });
    login.value = keep.some(function (o) { return o.value === cur; }) ? cur : '';
  }
  var l = login ? login.value : '';
  var said = [];
  document.querySelectorAll('[data-login-warn]').forEach(function (w) {
    var other = l === '' && m !== '' && w.dataset.loginMachine && w.dataset.loginMachine !== m;
    w.hidden = w.dataset.loginWarn !== l || !!other;
    if (!w.hidden) said.push(w.innerText.replace(/\s+/g, ' ').trim());
  });
  var live = document.getElementById('task-runs-login-live');
  if (live && !quiet) live.textContent = said.join('. ');
}

// --- selects that submit on change --------------------------------------------
document.addEventListener('change', function (e) {
  var el = e.target;
  if (!el.matches) return;
  if (el.id === 'task-runs-profile' || el.id === 'task-runs-runner') {
    showLoginWarnings();
  } else if (el.matches('[data-change-submit]') && el.form) {
    el.form.requestSubmit();
  } else if (el.matches('[data-change-status]') && el.form) {
    // A status that needs a note (done, cancelled) reveals the reason field
    // first; any other status is saved at once.
    var r = el.form.elements.reason;
    var o = el.selectedOptions[0];
    if (r && o && o.dataset.note) {
      r.placeholder = o.dataset.note;
      r.required = o.dataset.req === '1';
      r.hidden = false;
      r.focus();
    } else {
      el.form.requestSubmit();
    }
  }
});

// --- clicks ------------------------------------------------------------------
// data-reason-open="#id" on a button reveals the hidden reason row #id (the
// Someday drop field under a task) and focuses its input; data-reason-close
// on a button inside it hides the row again and gives focus back.
function closeReason(row) {
  row.hidden = true;
  var field = row.querySelector('input');
  if (field) field.value = '';
  var opener = document.querySelector('[data-reason-open="#' + row.id + '"]');
  if (opener) { opener.setAttribute('aria-expanded', 'false'); opener.focus(); }
}
document.addEventListener('click', function (e) {
  // data-login-pick="<value>" on a button in a near-limit warning selects that
  // login in the picker (one click); the start itself stays the owner's.
  var pick = e.target.closest && e.target.closest('[data-login-pick]');
  if (pick) {
    var sel = document.getElementById('task-runs-profile');
    if (sel) {
      sel.value = pick.dataset.loginPick;
      sel.dispatchEvent(new Event('change', { bubbles: true }));
      sel.focus();
    }
    return;
  }
  var open = e.target.closest && e.target.closest('[data-reason-open]');
  if (open) {
    var row = document.querySelector(open.dataset.reasonOpen);
    if (!row) return;
    row.hidden = false;
    open.setAttribute('aria-expanded', 'true');
    var inp = row.querySelector('input');
    if (inp) inp.focus();
    return;
  }
  var close = e.target.closest && e.target.closest('[data-reason-close]');
  if (close) {
    var r = document.querySelector(close.dataset.reasonClose);
    if (r) closeReason(r);
    return;
  }
  var back = e.target.closest && e.target.closest('[data-history-back]');
  if (back) {
    if (history.length > 1) history.back();
    else location.href = back.dataset.historyBack;
    return;
  }
  var copy = e.target.closest && e.target.closest('[data-copy-from]');
  if (copy) {
    var src = document.querySelector(copy.dataset.copyFrom);
    var note = copy.nextElementSibling; // the sr-only live region after the button
    if (!src || !navigator.clipboard) return;
    navigator.clipboard.writeText(src.textContent).then(function () {
      copy.textContent = 'COPIED';
      if (note) note.textContent = 'copied';
    }, function () {
      copy.textContent = 'FAILED';
      if (note) note.textContent = 'copy failed';
    }).finally(function () {
      setTimeout(function () { copy.textContent = 'COPY'; }, 1500);
    });
  }
});

// A rejected save (422) leaves the editor open: let leaving the field save again.
document.addEventListener('htmx:afterRequest', function (e) {
  var form = e.detail.elt;
  if (!form || e.detail.successful || !form.querySelectorAll) return;
  form.querySelectorAll('[data-done]').forEach(function (f) { delete f.dataset.done; });
});

// A form with data-reset-on-success empties itself after a successful request.
document.addEventListener('htmx:afterRequest', function (e) {
  var form = e.detail.elt;
  if (form && form.hasAttribute && form.hasAttribute('data-reset-on-success') && e.detail.successful) form.reset();
});

// --- live cards ----------------------------------------------------------------
// Slow poll while the push stream is down: a body event on a timer, only
// when app.js says the stream is off. Cards listen with
// "poll-offline-5m from:body" instead of "every 5m [window.iamStreamOff]"
// (hx-trigger filters need eval).
[['30s', 30000], ['60s', 60000], ['5m', 300000]].forEach(function (p) {
  setInterval(function () {
    if (window.iamStreamOff) htmx.trigger(document.body, 'poll-offline-' + p[0]);
    // Always-on poll for views with no push event of their own (the
    // sessions page: hooks change it on every tool call, too often to push).
    htmx.trigger(document.body, 'poll-' + p[0]);
  }, p[1]);
});

// data-skip-while="events|mode|selector" (internal/task/views/push.go,
// skipWhile): drop a push-triggered refresh while the reader works in the
// card. events: space separated names, a name also matches "name-<id>".
// mode: any (selector matches), free (same, plus window.iamFree remembers
// the skipped push), busy (window.iamBusy: a form inside is focused or edited).
// A push held by a "busy" or "any" guard is remembered per card and sent
// again once the guard lets go (the field was saved, cancelled or hidden),
// so what an agent changed meanwhile shows without waiting for the next
// change. "free" guards do their own catch-up (iamFree in app.js).
var heldPushes = new Map(); // card element -> event name that was held
var heldTimer = null;
function guardHolds(rule) {
  var parts = rule.split('|');
  if (parts.length !== 3) return false;
  if (parts[1] === 'any') return !!document.querySelector(parts[2]);
  if (parts[1] === 'free') return !window.iamFree(parts[2]);
  if (parts[1] === 'busy') return window.iamBusy(parts[2]);
  return false;
}
function replayHeld() {
  heldPushes.forEach(function (name, elt) {
    if (!elt.isConnected) { heldPushes.delete(elt); return; }
    if (guardHolds(elt.dataset.skipWhile)) return;
    heldPushes.delete(elt);
    // The card listens with "from:body", so the same event goes to the body.
    document.body.dispatchEvent(new CustomEvent(name));
  });
  if (!heldPushes.size && heldTimer) { clearInterval(heldTimer); heldTimer = null; }
}
// Focus leaving a field is the prompt moment; the timer covers a form that
// was hidden or emptied without a blur.
document.addEventListener('focusout', function () {
  if (heldPushes.size) setTimeout(replayHeld, 300);
});
document.addEventListener('htmx:confirm', function (e) {
  var elt = e.detail.elt;
  var ev = e.detail.triggeringEvent;
  var rule = elt && elt.dataset && elt.dataset.skipWhile;
  if (!rule || !ev) return;
  var parts = rule.split('|');
  if (parts.length !== 3) return;
  var names = parts[0].split(' ');
  var hit = names.some(function (n) { return ev.type === n || ev.type.indexOf(n + '-') === 0; });
  if (!hit) return;
  var skip;
  if (parts[1] === 'any') skip = !!document.querySelector(parts[2]);
  else if (parts[1] === 'free') skip = !window.iamFree(parts[2]);
  else if (parts[1] === 'busy') skip = window.iamBusy(parts[2]);
  if (!skip) { heldPushes.delete(elt); return; }
  e.preventDefault();
  if (parts[1] !== 'free') {
    heldPushes.set(elt, ev.type);
    if (!heldTimer) heldTimer = setInterval(replayHeld, 1500);
  }
});

// The run line (#task-runs) refreshes itself while a run is live or when
// something changes. A login picked for the next start must survive such a
// refresh (a GET), or the owner would start on the default login without
// noticing; after a start (a POST) the pick is spent and the picker is fresh.
var pickedLogin = null;
var pickedMachine = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  if (!t || t.id !== 'task-runs') return;
  var sel = document.getElementById('task-runs-profile');
  var verb = e.detail.requestConfig && e.detail.requestConfig.verb;
  var ms = document.getElementById('task-runs-runner');
  pickedLogin = sel && sel.value && verb === 'get' ? sel.value : null;
  // The machine the login was picked for goes with it, or the login would be
  // reset when the machine select comes back at its default.
  pickedMachine = pickedLogin && ms && ms.tagName === 'SELECT' ? ms.value : null;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'task-runs' || !pickedLogin) return;
  var sel = document.getElementById('task-runs-profile');
  var v = pickedLogin;
  pickedLogin = null;
  if (!sel) return;
  var ms = document.getElementById('task-runs-runner');
  if (pickedMachine !== null && ms && ms.tagName === 'SELECT') ms.value = pickedMachine;
  pickedMachine = null;
  showLoginWarnings();
  sel.value = v;
  if (sel.value === v) sel.dispatchEvent(new Event('change', { bubbles: true }));
});

// First paint of the run line: apply the machine filter to the login picker
// (the server also renders those options disabled, for a page without script),
// without announcing anything.
document.addEventListener('htmx:afterSwap', function (e) {
  if (e.detail.target && e.detail.target.id === 'task-runs') showLoginWarnings(true);
});

// data-focus-here: after the answer to a Make default press (and only then,
// not after the panel's own polling), the first such element in the swapped
// panel takes focus (tabindex=-1), so a keyboard user lands on it instead of
// at the top of the page.
document.addEventListener('htmx:afterSwap', function (e) {
  var cfg = e.detail.requestConfig;
  if (!cfg || !/\/default-login$/.test(cfg.path || '')) return;
  var t = e.detail.target;
  var el = t && t.querySelector && t.querySelector('[data-focus-here]');
  if (el) el.focus();
});

// data-keep-focus: a panel that swaps itself out (the sessions list after a
// Send) gives focus back to the field that had it, so the next message does
// not need a Tab-through from the top.
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  if (!t || !t.hasAttribute || !t.hasAttribute('data-keep-focus')) return;
  var a = document.activeElement;
  // data-focus-after: the clicked control goes away with the swap (a row's
  // CANCEL); focus moves to the named element of the new card instead.
  if (a && a.dataset && a.dataset.focusAfter) {
    window.iamKeepFocus = a.dataset.focusAfter;
    // The named element may be absent in the new card (no form when no
    // session is live); data-focus-fallback names where focus goes then.
    window.iamKeepFocusFallback = a.dataset.focusFallback || null;
    return;
  }
  // A clicked submit button has no id. In a rename form (it comes back
  // closed) focus goes to its summary; otherwise to the form's field.
  if (a && !a.id && a.form) {
    var d = a.form.closest('details[data-busy-open]');
    a = d ? d.querySelector(':scope > summary[id]') : a.form.querySelector('input[id], textarea[id]');
  }
  window.iamKeepFocus = a && a.id && t.contains(a) ? a.id : null;
});
document.addEventListener('htmx:afterSettle', function () {
  if (!window.iamKeepFocus) return;
  var el = document.getElementById(window.iamKeepFocus) ||
    (window.iamKeepFocusFallback && document.getElementById(window.iamKeepFocusFallback));
  window.iamKeepFocus = null;
  window.iamKeepFocusFallback = null;
  if (el) el.focus();
});

// data-keep-open: <details> that must stay open through a self-swap (the
// sessions page's Idle panel and its rows), without pausing the refresh.
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  window.iamOpen = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('details[open][data-keep-open][id]'), function (d) { return d.id; })
    : null;
});
document.addEventListener('htmx:afterSwap', function () {
  (window.iamOpen || []).forEach(function (id) {
    var d = document.getElementById(id);
    if (d) d.open = true;
  });
  window.iamOpen = null;
});

// data-code-lookup: the code field of the Access page (form[data-code-form]).
// - When the field holds a whole pairing code (8 characters of the code
//   alphabet, dashes and spaces ignored) the lookup runs by itself: the form
//   listens for the htmx event "lookup" (hx-trigger="submit, lookup", no
//   filter expression). Enter does the same lookup; neither approves
//   anything, Approve is its own button. The same value is not looked up
//   twice in a row.
// - Fewer than 8 characters never reach the server (htmx:confirm is
//   cancelled): the card says "A code has 8 characters" in its message slot
//   ([data-code-msg]) and no lookup try is spent.
// - When the field stops holding the code a shown confirm card belongs to
//   ([data-confirm-code]), the stale card and the old message go away.
var iamCodeAlphabet = /[^ABCDEFGHJKMNPQRSTUVWXYZ23456789]/g; // devicelogin.UserCodeAlphabet
var iamCodeTimer = null;
var iamCodeLast = '';
function iamCleanCode(v) { return String(v).toUpperCase().replace(iamCodeAlphabet, ''); }

document.addEventListener('input', function (e) {
  var el = e.target;
  if (!el.matches || !el.matches('[data-code-lookup]') || !el.form) return;
  var code = iamCleanCode(el.value);
  var area = el.closest('#access-code');
  if (area) {
    area.querySelectorAll('[data-confirm-code]').forEach(function (c) {
      if (c.dataset.confirmCode !== code) c.remove();
    });
    var msg = area.querySelector('[data-code-msg]');
    if (msg) { msg.hidden = true; msg.textContent = ''; }
  }
  clearTimeout(iamCodeTimer);
  if (code.length !== 8) { iamCodeLast = ''; return; }
  if (code === iamCodeLast) return;
  iamCodeTimer = setTimeout(function () {
    iamCodeLast = code;
    htmx.trigger(el.form, 'lookup');
  }, 150);
});

document.addEventListener('htmx:confirm', function (e) {
  var form = e.detail.elt;
  if (!form || !form.matches || !form.matches('form[data-code-form]')) return;
  var input = form.querySelector('[data-code-lookup]');
  if (!input || iamCleanCode(input.value).length === 8) return;
  e.preventDefault();
  var msg = form.closest('section').querySelector('[data-code-msg]');
  if (msg) { msg.textContent = 'A code has 8 characters.'; msg.hidden = false; }
  input.focus();
});

// data-autofocus: after the Access page swaps its code area, focus goes to
// the element the server marked: the Approve button of a found request (so
// Enter approves and Tab + Enter denies), or the code field after an error or
// an answer (cleared, ready for the next code). The caret goes to the end of
// the field (selecting would make the next key wipe a code that was only
// mistyped). Focus never scrolls by itself; an answer is scrolled into view
// under the sticky bar, a found request keeps its Approve button visible.
// The first paint marks nothing, so a phone keyboard does not pop up.
document.addEventListener('htmx:afterSettle', function (e) {
  var t = e.detail && e.detail.target;
  if (!t || t.id !== 'access-code') return;
  iamCodeLast = '';
  var f = t.querySelector('[data-autofocus]');
  if (!f) return;
  f.focus({ preventScroll: true });
  if (f.tagName === 'INPUT') f.setSelectionRange(f.value.length, f.value.length);
  var notice = t.querySelector('[data-testid="access-notice"]');
  if (notice) notice.scrollIntoView({ block: 'start' });
  else if (f.tagName !== 'INPUT') f.scrollIntoView({ block: 'nearest' });
});

// data-local-at on a form: its "at" field is a datetime-local value in the
// person's own time zone. The server reads RFC 3339 with a zone and stores
// UTC, so the browser converts it just before the request goes out.
document.addEventListener('htmx:configRequest', function (e) {
  var elt = e.detail.elt;
  if (!elt || !elt.hasAttribute || !elt.hasAttribute('data-local-at')) return;
  var v = e.detail.parameters.at;
  var d = v ? new Date(v) : null;
  if (d && !isNaN(d.getTime())) e.detail.parameters.at = d.toISOString();
});

// data-min-now on a datetime-local field: the earliest choice is the
// current minute, so a time in the past cannot be picked. Set when the
// field gets focus, so it is current even on a card that stayed open.
document.addEventListener('focusin', function (e) {
  var t = e.target;
  if (!t || !t.hasAttribute || !t.hasAttribute('data-min-now')) return;
  var d = new Date();
  d.setSeconds(0, 0);
  var p = function (n) { return String(n).padStart(2, '0'); };
  t.min = d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + 'T' + p(d.getHours()) + ':' + p(d.getMinutes());
});

// Escape in an open Someday reason field closes it, like Cancel.
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape' || !e.target.closest) return;
  var row = e.target.closest('tr.t-row-decide');
  if (row && !row.hidden) closeReason(row);
});

// --- RETRY of a lazy block that failed to load ------------------------------
// data-lazy-retry (the button app.js puts into the failure line): asks for the
// block again. A plain hx-trigger="load" is run once by htmx and listens for no
// event, so a synthetic "load" would do nothing: send the request itself.
// While it runs the button says so; if it fails again app.js puts the line
// back (and focus on its new button), if it works the placeholder is replaced.
document.addEventListener('click', function (e) {
  var btn = e.target.closest && e.target.closest('[data-lazy-retry]');
  if (!btn) return;
  var host = btn.closest('[hx-get]');
  if (!host) return;
  btn.disabled = true;
  btn.textContent = 'RETRYING…';
  host.setAttribute('data-lazy-retrying', '');
  htmx.ajax('GET', host.getAttribute('hx-get'), {
    source: host, target: host, swap: host.getAttribute('hx-swap') || 'outerHTML'
  });
});

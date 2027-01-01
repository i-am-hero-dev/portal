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
//   data-key-escape="reset"    Escape puts back the value the field came with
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
  // Escape on the Cancel button of an editor is Cancel, as in its field.
  if (e.key === 'Escape' && e.target.matches && e.target.matches('[data-focus-back] [data-cancel]')) {
    e.preventDefault();
    e.target.click();
    return;
  }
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
  if (e.key === 'Escape' && el.dataset.keyEscape === 'reset') {
    e.preventDefault();
    el.value = el.defaultValue;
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

// Leaving an editor saves it, unless Enter or Escape already handled it. Going
// from the field to the editor's own Cancel is not leaving yet.
document.addEventListener('focusout', function (e) {
  var form = e.target.form;
  if (!form || !form.isConnected || form.contains(e.relatedTarget)) return;
  var field = form.querySelector('[data-blur-submit]');
  if (field && !field.dataset.done) {
    field.dataset.done = '1';
    form.requestSubmit();
  }
  // A choice made with the arrow keys (see below) counts now too. A status that
  // needs a note only shows its note field: the person is already elsewhere, so
  // the focus must not come back.
  var keyed = form.querySelector('select[data-keyed]');
  if (!keyed) return;
  if (!showNote(keyed)) setTimeout(function () { if (keyed.isConnected) saveKeyed(keyed); }, 0);
});
// Cancel throws the text and the choice away: closing the editor must not save them.
document.addEventListener('click', function (e) {
  var cancel = e.target.closest && e.target.closest('[data-cancel]');
  if (!cancel || !cancel.form) return;
  cancel.form.querySelectorAll('[data-blur-submit]').forEach(function (f) { f.dataset.done = '1'; });
  cancel.form.querySelectorAll('[data-keyed]').forEach(function (f) { delete f.dataset.keyed; });
}, true);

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
// With a closed list the arrow keys (and a typed letter) change the value at
// once on Windows and Linux: such a change comes within the key press itself. It
// is a step on the way, so it is saved with Enter or on leaving the editor. A choice from the open list
// comes later and is saved at once.
var selectKeyAt = -1000;
// showNote reveals and returns the note field when the chosen status needs one,
// and takes it away again when the next choice needs none: a required empty
// field would hold the form back. Text typed for one choice is not kept for
// another: a cancel reason must not become the explanation of a close.
function showNote(el) {
  var r = el.form.elements.reason;
  var o = el.selectedOptions[0];
  if (!r || !o) return null;
  if (!o.dataset.note) {
    r.required = false;
    r.hidden = true;
    r.value = '';
    return null;
  }
  if (r.placeholder !== o.dataset.note) r.value = '';
  r.placeholder = o.dataset.note;
  r.required = o.dataset.req === '1';
  r.hidden = false;
  return r;
}
function saveKeyed(el) {
  if (!el.dataset.keyed) return;
  selectKeyAt = -1000;
  delete el.dataset.keyed;
  el.dispatchEvent(new Event('change', { bubbles: true }));
}
document.addEventListener('keydown', function (e) {
  var el = e.target;
  if (!el.matches || !el.matches('[data-change-submit],[data-change-status]')) return;
  if (e.key === 'Enter' && el.dataset.keyed) {
    e.preventDefault();
    saveKeyed(el);
    return;
  }
  if (e.key === 'Escape') delete el.dataset.keyed;
  selectKeyAt = performance.now();
}, true);
document.addEventListener('change', function (e) {
  var el = e.target;
  if (!el.matches) return;
  if (el.matches('[data-change-submit],[data-change-status]')) {
    if (performance.now() - selectKeyAt < 50) { el.dataset.keyed = '1'; return; }
    delete el.dataset.keyed;
  }
  if (el.id === 'task-runs-profile' || el.id === 'task-runs-runner') {
    showLoginWarnings();
  } else if (el.matches('[data-change-submit]') && el.form) {
    el.form.requestSubmit();
  } else if (el.matches('[data-change-status]') && el.form) {
    // A status that needs a note (done, cancelled) reveals the reason field
    // first; any other status is saved at once.
    var note = showNote(el);
    if (note) note.focus(); else el.form.requestSubmit();
  }
});

// --- order of the subtasks on a touch screen -----------------------------------
// data-sub-order shows or hides the arrows of the Subtasks section. The section is
// drawn again after every move and every push, so the choice is kept here, for
// the task it was made on.
var orderingSubs = null; // hx-get of the section whose arrows are shown
function showOrdering() {
  var section = document.getElementById('subtask-section');
  var button = section && section.querySelector('[data-sub-order]');
  if (!button) return;
  var on = section.getAttribute('hx-get') === orderingSubs;
  section.classList.toggle('t-sub-ordering', on);
  button.setAttribute('aria-pressed', String(on));
}
document.addEventListener('click', function (e) {
  var button = e.target.closest && e.target.closest('[data-sub-order]');
  if (!button) return;
  var url = button.closest('#subtask-section').getAttribute('hx-get');
  orderingSubs = orderingSubs === url ? null : url;
  showOrdering();
});
// After settling: htmx writes the attributes of the answer once more by then.
document.addEventListener('htmx:afterSettle', function (e) {
  showOrdering();
  // A row moved to the top or the bottom lost the arrow that was pressed: the
  // focus goes to its other arrow instead of the page.
  var cfg = e.detail.requestConfig;
  var m = cfg && cfg.elt && /^sub-(up|down)-(.+)$/.exec(cfg.elt.id || '');
  if (!m || document.getElementById(cfg.elt.id)) return;
  if (document.activeElement && document.activeElement !== document.body) return;
  var other = document.getElementById('sub-' + (m[1] === 'up' ? 'down' : 'up') + '-' + m[2]);
  if (other) other.focus();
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
// A row swapped in while its reason field is open: its button says so again.
document.addEventListener('htmx:load', function (e) {
  var opener = e.target.querySelector && e.target.querySelector('[data-reason-open]');
  var row = opener && document.querySelector(opener.dataset.reasonOpen);
  if (row) opener.setAttribute('aria-expanded', String(!row.hidden));
});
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

// The browser refuses an empty required field without any request and the editor
// stays open: leaving the field may save again. (invalid does not bubble.)
document.addEventListener('invalid', function (e) {
  delete e.target.dataset.done;
}, true);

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
// The slow poll of a stream that is down (poll-offline-*) is always among them.
// mode: any (selector matches), busy (a form inside is focused or edited),
// touched (it is on the screen and somebody touched the page a moment ago).
// A push held by a guard is remembered per card and sent
// again once the guard lets go (the field was saved, cancelled or hidden),
// so what an agent changed meanwhile shows without waiting for the next
// change.
var heldPushes = new Map(); // card element -> event name that was held
var heldTimer = null;
function guardHolds(rule) {
  var parts = rule.split('|');
  if (parts.length !== 3) return false;
  if (parts[1] === 'any') return !!document.querySelector(parts[2]);
  if (parts[1] === 'busy') return window.iamBusy(parts[2]);
  if (parts[1] === 'touched') return performance.now() - lastTouch < TOUCH_REST && onScreen(document.querySelector(parts[2]));
  return false;
}
// "touched" lets a list rest while somebody scrolls or presses on the page and the
// list is on the screen. The scroll event does not count: scripts scroll too.
var TOUCH_REST = 10000; // ms
var lastTouch = -TOUCH_REST;
['touchstart', 'touchmove', 'pointerdown', 'wheel', 'keydown'].forEach(function (name) {
  document.addEventListener(name, function () { lastTouch = performance.now(); }, { passive: true, capture: true });
});
function onScreen(el) {
  var r = el && el.getBoundingClientRect();
  return !!r && r.height > 0 && r.bottom > 0 && r.top < window.innerHeight;
}
function replayHeld() {
  heldPushes.forEach(function (name, elt) {
    if (!elt.isConnected) { heldPushes.delete(elt); return; }
    if (guardHolds(elt.dataset.skipWhile)) return;
    heldPushes.delete(elt);
    // A press on the freshness dot was for this card alone.
    if (name === 'fresh-refresh') { htmx.trigger(elt, name); return; }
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
// holdPush says whether this refresh of elt, started by the push ev, must wait;
// if so it is remembered.
function holdPush(elt, ev) {
  var rule = elt && elt.dataset && elt.dataset.skipWhile;
  if (!rule || !ev) return false;
  var parts = rule.split('|');
  if (parts.length !== 3) return false;
  var names = parts[0].split(' ');
  // The slow poll while the stream is down refreshes every card, so every
  // guard holds it, named or not.
  names.push('poll-offline');
  var hit = names.some(function (n) { return ev.type === n || ev.type.indexOf(n + '-') === 0; });
  if (!hit) return false;
  if (!guardHolds(rule)) { heldPushes.delete(elt); return false; }
  heldPushes.set(elt, ev.type);
  if (!heldTimer) heldTimer = setInterval(replayHeld, 1500);
  return true;
}
// A push that comes while its card is still waiting for an answer asks again
// after that answer: it may have been read before the change. htmx would queue the
// second request on the card itself, and the answer replaces the card (outerHTML),
// so on a slow connection the newest change never showed. Only that card asks: the
// event sent to the body again would wake every card, and slow ones each other.
var cardsLoading = new Map(); // element with a request on its way -> when it left
var latePushes = new Map(); // element -> event name that came meanwhile
// The place of a card on a fresh page hears only "load": what it wakes on comes
// with the card. So the events of the time in between are kept for it here.
var missedPushes = new Map(); // place with a request on its way -> event name -> came late (not in the first 50 ms)
// A trigger with "delay:" asks some seconds after the push. When an answer
// replaces the card in that time, htmx's timer goes with the old card: the push
// is kept here and the new card asks when the delay is over.
var delayedPushes = new Map(); // element with a request on its way -> {name, at}
// bodyTriggers lists what elt wakes on from the body: [["gtd-changed", "from:body", "delay:2s"], ...].
function bodyTriggers(elt) {
  return (elt.getAttribute('hx-trigger') || '').split(',').map(function (t) { return t.trim().split(' '); })
    .filter(function (t) { return t.indexOf('from:body') > 0; });
}
function delayOf(t) {
  var word = t.find(function (word) { return word.indexOf('delay:') === 0; });
  return word ? htmx.parseInterval(word.slice(6)) : 0;
}
// However early the push comes: a quick answer may have been read before it, and
// a repeat after the delay costs one request for a whole burst.
function keepDelayed(name) {
  cardsLoading.forEach(function (left, card) {
    if (!card.id) return;
    bodyTriggers(card).forEach(function (t) {
      if (t[0] === name && delayOf(t)) delayedPushes.set(card, { name: name, at: performance.now() + delayOf(t) });
    });
  });
}
document.addEventListener('htmx:beforeSend', function (e) {
  var elt = e.detail.requestConfig.elt;
  cardsLoading.set(elt, performance.now());
  if (elt.id && elt.getAttribute('hx-trigger') === 'load') missedPushes.set(elt, new Map());
});
// Which events matter is known only when the cards are there, so every name is
// kept. The extension is on the body (layout.templ): htmx tells it each event it
// sends, a push of the live stream as well as one named by a header of an answer.
htmx.defineExtension('missed-pushes', {
  onEvent: function (name, ev) {
    if (name.indexOf('htmx:') === 0) return;
    if (document.body.contains(ev.target)) keepDelayed(name); // a header's event bubbles up to the body
    missedPushes.forEach(function (names, place) {
      names.set(name, names.get(name) || performance.now() - cardsLoading.get(place) > 50);
    });
  }
});
// askMissed asks for what came to the place of elt, or into it, and wakes on one
// of the names: each part once and by itself, as if it had been there in time.
// As below, a push of the first 50 ms counts as seen, but not for a delayed part.
function askMissed(elt, names) {
  var came = elt.isConnected ? [elt]
    : document.querySelectorAll(elt.getAttribute('hx-select-oob') || '#' + CSS.escape(elt.id));
  came.forEach(function (card) {
    if ((elt.iamAwake || []).indexOf(card.id) >= 0) return; // it heard them itself
    [card].concat(Array.from(card.querySelectorAll('[hx-get][hx-trigger*="from:body"]'))).forEach(function (part) {
      var name = bodyTriggers(part).filter(function (t) { return names.get(t[0]) || (names.has(t[0]) && delayOf(t)); })
        .map(function (t) { return t[0]; })[0];
      if (name) askAgain(part, name);
    });
  });
}
function requestEnded(e) {
  var elt = e.detail.requestConfig.elt; // detail.elt is the parent once the card was replaced
  var name = latePushes.get(elt);
  var missed = missedPushes.get(elt);
  var delayed = delayedPushes.get(elt);
  delayedPushes.delete(elt);
  cardsLoading.delete(elt);
  latePushes.delete(elt);
  missedPushes.delete(elt);
  if (missed && missed.size) setTimeout(function () { askMissed(elt, missed); }, 100);
  if (delayed && !name) {
    setTimeout(function () {
      // A card that was not replaced still has its own timer.
      if (!elt.isConnected) askAgain(document.getElementById(elt.id), delayed.name);
    }, Math.max(100, delayed.at - performance.now()));
  }
  // By then htmx is done with the answer that brought the new card.
  if (!name) return;
  setTimeout(function () {
    // A group of cards goes away once it has answered: askMissed is for its cards.
    askAgain(elt.isConnected ? elt : document.getElementById(elt.id), name);
  }, 100);
}
document.addEventListener('htmx:afterRequest', requestEnded);
// data-live-list: a refresh must not take away a row whose own request is on its
// way: its result or error would have nowhere to show. The list asks again after it.
var heldLists = new Set();
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target, cfg = e.detail.requestConfig;
  if (!t || !t.matches || !t.matches('[data-live-list]') || !cfg || cfg.verb !== 'get') return;
  if (!t.querySelector('.htmx-request[hx-post], .htmx-request[hx-delete]')) return;
  e.detail.shouldSwap = false;
  heldLists.add(t);
});
document.addEventListener('htmx:afterRequest', function (e) {
  if (!heldLists.size || e.detail.requestConfig.verb === 'get') return;
  setTimeout(function () {
    heldLists.forEach(function (list) {
      if (list.isConnected && list.querySelector('.htmx-request[hx-post], .htmx-request[hx-delete]')) return;
      heldLists.delete(list);
      if (list.isConnected) askAgain(list, 'fresh-refresh');
    });
  }, 100);
});
document.addEventListener('htmx:onLoadError', requestEnded); // the swap failed: no afterRequest
function askAgain(card, name) {
  // A request that started meanwhile already reads the newest state.
  if (!card || cardsLoading.has(card) || !card.hasAttribute('hx-get')) return;
  htmx.ajax('GET', card.getAttribute('hx-get'), { source: card, event: new CustomEvent(name, { detail: { again: true } }) })
    .catch(function () {}); // htmx:sendError has already told the page
}
// One push can wake every card of a page: when the stream comes back they all
// ask, and each request then waits for the others on the server. So a page asks
// for a few cards at a time and the rest wait for their turn.
var PUSHES_AT_ONCE = 3;
var SLOW_ANSWER = 5000; // ms; a card that waits longer for its answer holds nobody up
var pushedCards = new Set(); // cards that ask because of a push
var turnQueue = new Map(); // card that waits for its turn -> detail of its htmx:confirm
var turnTimer = null;
function turnFree() {
  var asking = 0;
  pushedCards.forEach(function (card) {
    if (!cardsLoading.has(card)) pushedCards.delete(card);
    else if (performance.now() - cardsLoading.get(card) < SLOW_ANSWER) asking++;
  });
  return asking < PUSHES_AT_ONCE;
}
// planTurns wakes the queue when the first of the requests on their way becomes a
// slow one: its place is free then, however late the others left.
function planTurns() {
  clearTimeout(turnTimer);
  turnTimer = null;
  if (!turnQueue.size) return;
  var wait = SLOW_ANSWER;
  pushedCards.forEach(function (card) {
    var left = cardsLoading.has(card) ? cardsLoading.get(card) + SLOW_ANSWER - performance.now() : 0;
    if (left > 0) wait = Math.min(wait, left);
  });
  if (turnFree()) wait = 0; // one became slow just now
  turnTimer = setTimeout(nextTurns, Math.ceil(wait));
}
function nextTurns() {
  turnQueue.forEach(function (d, elt) {
    if (!turnFree()) return;
    turnQueue.delete(elt);
    if (!elt.isConnected) {
      // Another answer replaced the card; it may have been read before the push.
      var now = elt.id && document.getElementById(elt.id);
      if (now && now.getAttribute('hx-get') === elt.getAttribute('hx-get')) askAgain(now, d.triggeringEvent.type);
      return;
    }
    // A request that left meanwhile reads the newest state; an editor may be open by now.
    if (cardsLoading.has(elt) || holdPush(elt, d.triggeringEvent)) return;
    pushedCards.add(elt);
    var sent = d.issueRequest(true);
    if (sent && sent.catch) sent.catch(function () {}); // htmx:sendError has already told the page
  });
  planTurns();
}
['htmx:afterRequest', 'htmx:onLoadError'].forEach(function (name) {
  document.addEventListener(name, function () { if (turnQueue.size) setTimeout(nextTurns, 0); });
});
document.addEventListener('htmx:confirm', function (e) {
  var elt = e.detail.elt;
  var ev = e.detail.triggeringEvent;
  if (holdPush(elt, ev)) {
    e.preventDefault();
  } else if (ev && ev.target === document.body && elt.id && cardsLoading.has(elt)) {
    // Pushes of one burst fire together: the request that just left sees them all.
    if (performance.now() - cardsLoading.get(elt) > 50) latePushes.set(elt, ev.type);
    e.preventDefault();
  } else if (ev && (ev.target === document.body || (ev.detail && ev.detail.again)) && e.detail.verb === 'get' && !e.detail.question) {
    if (cardsLoading.has(elt)) return; // a card without an id: htmx asks again after its answer
    if (!turnQueue.has(elt) && turnFree()) { pushedCards.add(elt); return; }
    turnQueue.set(elt, e.detail);
    e.preventDefault();
    if (!turnTimer) planTurns();
  }
});
// The editor may have been opened while the refresh was on its way: its answer
// is dropped then, and the refresh is repeated later.
document.addEventListener('htmx:beforeSwap', function (e) {
  var cfg = e.detail.requestConfig;
  if (cfg && holdPush(cfg.elt, cfg.triggeringEvent)) e.detail.shouldSwap = false;
});

// The run line (#task-runs) refreshes itself while a run is live or when
// something changes. A machine or login picked for the next start must survive
// such a refresh (a GET), or the owner would start on the default one without
// noticing. It also survives a start the server refused (.t-form-error in the
// row), or the next press would go to the default one. After a real start the
// pick is spent and the picker is fresh. A pick that is gone from the list
// cannot be kept: the row then says so until the person picks again or starts.
var pickedRun = null; // {verb, machine, login}; machine and login null when not picked
var gonePick = null; // {row, name, said}: a pick that is gone, for the task of that row only
function runRow() { var row = document.getElementById('task-runs'); return row ? row.getAttribute('hx-get') : ''; }
function pickOf(sel) { return { value: sel.value, name: sel.selectedOptions[0] ? sel.selectedOptions[0].textContent : sel.value }; }
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  if (!t || t.id !== 'task-runs') return;
  var ms = document.getElementById('task-runs-runner');
  var sel = document.getElementById('task-runs-profile');
  var machine = ms && ms.tagName === 'SELECT' ? ms : null;
  var first = machine && machine.querySelector('option[selected]'); // the default when the row was drawn
  var login = sel && sel.value ? sel.value : null;
  // A login belongs to the machine it was picked for, so that one goes with it.
  var moved = machine && machine.value !== (first ? first.value : '');
  pickedRun = {
    verb: e.detail.requestConfig && e.detail.requestConfig.verb,
    machine: machine && (moved || login) ? pickOf(machine) : null,
    login: login
  };
});
function showGonePick() {
  var next = document.getElementById('task-runs-auto') || document.getElementById('task-runs-hands-on');
  // Links between tasks do not reload the page, so this may be another task.
  if (gonePick && gonePick.row !== runRow()) gonePick = null;
  if (!gonePick || !next) return; // no start button: a run is going
  var line = document.createElement('span');
  line.className = 't-form-error basis-full';
  // Said once: the line is drawn again by every refresh.
  if (!gonePick.said) line.setAttribute('role', 'alert');
  gonePick.said = true;
  line.setAttribute('data-gone-pick', '');
  line.textContent = gonePick.name + ' is no longer available, the start will not use it';
  next.insertAdjacentElement('beforebegin', line);
}
document.addEventListener('change', function (e) {
  if (e.target.id !== 'task-runs-runner' && e.target.id !== 'task-runs-profile') return;
  gonePick = null;
  document.querySelectorAll('[data-gone-pick]').forEach(function (l) { l.remove(); });
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'task-runs' || !pickedRun) return;
  var picked = pickedRun;
  pickedRun = null;
  if (picked.verb !== 'get' && !document.querySelector('#task-runs .t-form-error')) { gonePick = null; return; }
  var ms = document.getElementById('task-runs-runner');
  var sel = document.getElementById('task-runs-profile');
  if (picked.machine) {
    if (ms && ms.tagName === 'SELECT') ms.value = picked.machine.value;
    // With one machine left the row has a hidden field or none. "Any machine"
    // cannot be gone.
    if (picked.machine.value && (!ms || ms.value !== picked.machine.value)) {
      gonePick = { row: runRow(), name: picked.machine.name.replace(/ \(offline\)$/, '') };
      if (ms && ms.tagName === 'SELECT') {
        var def = ms.querySelector('option[selected]');
        ms.value = def ? def.value : '';
      }
    }
  }
  if (picked.login) {
    showLoginWarnings();
    if (sel) sel.value = picked.login;
    if (sel && sel.value === picked.login) {
      showLoginWarnings();
    } else {
      if (sel) sel.value = '';
      gonePick = gonePick || { row: runRow(), name: 'The picked login' };
    }
  }
  showGonePick();
});

// First paint of the run line: apply the machine filter to the login picker
// (the server also renders those options disabled, for a page without script),
// without announcing anything.
// On a fresh page the row comes out of band, with its group of cards.
['htmx:oobAfterSwap', 'htmx:afterSwap'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    if (e.detail.target && e.detail.target.id === 'task-runs') showLoginWarnings(true);
  });
});

// data-drops-form="<id>": a select that loads other values into its form. It asks
// before it drops something typed or chosen there; on "no" it goes back to the
// value of the field with that id, the one whose values are in the form. So it
// does when the values did not come.
document.addEventListener('htmx:confirm', function (e) {
  var pick = e.detail.elt;
  if (!pick || !pick.matches || !pick.matches('select[data-drops-form]') || !pick.form) return;
  var drawn = document.getElementById(pick.dataset.dropsForm);
  var changed = pick.form.hasAttribute('data-unsaved') || Array.prototype.some.call(pick.form.elements, function (f) {
    if (f === pick || f.type === 'hidden') return false;
    if (f.type === 'checkbox' || f.type === 'radio') return f.checked !== f.defaultChecked;
    if (f.tagName === 'SELECT') {
      var first = Array.prototype.find.call(f.options, function (o) { return o.defaultSelected; }) || f.options[0];
      return !!first && f.value !== first.value;
    }
    return 'defaultValue' in f && f.value !== f.defaultValue;
  });
  if (!changed) return;
  if (drawn && drawn.value === pick.value) { e.preventDefault(); return; } // its values are here, with what was typed
  if (window.confirm('What you changed for ' + (drawn ? drawn.value : 'this one') + ' is not saved. Drop it and show ' + pick.value + '?')) return;
  e.preventDefault();
  if (drawn) pick.value = drawn.value;
});

['htmx:sendError', 'htmx:timeout', 'htmx:responseError'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var pick = e.detail.elt;
    var drawn = pick && pick.matches && pick.matches('select[data-drops-form]') && document.getElementById(pick.dataset.dropsForm);
    if (drawn) pick.value = drawn.value;
  });
});

// data-one-notice: the parts of the panel answer for themselves, but only the last
// action has a say: its answer takes the notices (data-part-notice) of the others.
document.addEventListener('htmx:afterSwap', function (e) {
  var t = e.detail.target, cfg = e.detail.requestConfig;
  var panel = t && t.closest && cfg && cfg.verb !== 'get' && t.closest('[data-one-notice]');
  if (!panel) return;
  var top = t.getBoundingClientRect().top;
  panel.querySelectorAll('[data-part-notice]').forEach(function (n) { if (!t.contains(n)) n.remove(); });
  var moved = t.getBoundingClientRect().top - top;
  if (moved) window.scrollBy({ top: moved, behavior: 'instant' });
});
// What was refused is said by its own part: "saved" of the action before must not stand next to it.
document.addEventListener('htmx:responseError', function (e) {
  var elt = e.detail.elt;
  var panel = elt.closest && !elt.matches('[data-live-list]') && elt.closest('[data-one-notice]');
  if (panel) panel.querySelectorAll('[data-part-notice]').forEach(function (n) { n.remove(); });
});

// A 409 that carries its form again (the QA findings of an epic) is shown in place, not
// reported as a failed request.
document.addEventListener('htmx:beforeSwap', function (e) {
  var d = e.detail;
  if (!d.xhr || d.xhr.status !== 409 || d.xhr.getResponseHeader('X-Confirm-Form') !== '1') return;
  d.shouldSwap = true;
  d.isError = false;
});

// data-focus-here: after the answer to a Make default press (and only then,
// not after the panel's own polling), the first such element in the swapped
// panel takes focus (tabindex=-1), so a keyboard user lands on it instead of
// at the top of the page. After the settle: before it htmx has not wired the
// new buttons yet, and a quick Enter on one of them did nothing.
document.addEventListener('htmx:afterSettle', function (e) {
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
  // A form can name it too: its pressed button is disabled during the request
  // and has lost the focus by now.
  var cfg = e.detail.requestConfig;
  if (cfg && cfg.elt && cfg.elt.tagName === 'FORM' && cfg.elt.dataset.focusAfter) a = cfg.elt;
  // A button that removes its row knows where the focus goes (data-focus-next, app.js).
  if (a && a.matches('[data-focus-next]') && (cfg && cfg.verb !== 'get' && cfg.elt && cfg.elt.contains(a) || window.rowGoes && window.rowGoes.at === a)) {
    window.iamKeepFocus = null;
    return;
  }
  // data-focus-after: the clicked control goes away with the swap (a row's
  // CANCEL); focus moves to the named element of the new card instead.
  // Not for the panel's own refresh: the control is still there then.
  if (a && a.dataset && a.dataset.focusAfter && !(cfg && cfg.elt === t)) {
    window.iamKeepFocus = a.dataset.focusAfter;
    // data-scroll-after: a page of a list, which may begin above the screen.
    window.iamKeepFocusScroll = a.hasAttribute('data-scroll-after');
    // The named element may be absent in the new card (no form when no
    // session is live); data-focus-fallback names where focus goes then.
    window.iamKeepFocusFallback = a.dataset.focusFallback || null;
    return;
  }
  // A clicked submit button has no id. In a rename form (it comes back
  // closed) focus goes to its summary; otherwise to the form's field.
  // Enter in the field of a rename form sends it too.
  if (a && a.form && (!a.id || cfg && cfg.elt === a.form)) {
    var d = a.form.closest('details[data-busy-open]');
    a = d ? d.querySelector(':scope > summary[id]') : a.id ? a : a.form.querySelector('input[id], textarea[id]');
  }
  // What had the focus may have no id, or be gone from the new card (a link to
  // a commit that is no longer named): data-focus-fallback on the panel says
  // where focus goes then, so it does not drop to the top of the page.
  var rest = a && t.contains(a) ? t.dataset.focusFallback || null : null;
  window.iamKeepFocus = a && a.id && t.contains(a) ? a.id : rest;
  window.iamKeepFocusFallback = rest;
});
document.addEventListener('htmx:afterSettle', function (e) {
  // The answer put the focus itself, on the field with the mistake.
  var a = document.activeElement;
  if (a && a.matches('[autofocus]')) {
    window.iamKeepFocus = null;
    // The browser leaves a field that is partly behind the sticky top bar where it
    // is. Only for the answer that brought it: a poll of another part comes here too.
    if (e.detail.target && e.detail.target.contains(a) && a.matches('[aria-invalid="true"]') && a.getBoundingClientRect().top < 96) a.scrollIntoView({ block: 'start' });
  }
  if (!window.iamKeepFocus) return;
  var el = document.getElementById(window.iamKeepFocus) ||
    (window.iamKeepFocusFallback && document.getElementById(window.iamKeepFocusFallback));
  window.iamKeepFocus = null;
  window.iamKeepFocusFallback = null;
  // The row went to a folded list (a released session is idle): focus the line that opens it.
  for (var d = el && el.closest('details'); d; d = d.parentElement.closest('details')) {
    var line = d.querySelector(':scope > summary');
    if (!d.open && line && !line.contains(el)) el = line;
  }
  if (el) el.focus({ preventScroll: true });
  if (el && window.iamKeepFocusScroll) el.scrollIntoView({ block: 'nearest' });
  window.iamKeepFocusScroll = false;
});

// A field that is moved into the new card (hx-preserve) keeps the focus, but the
// browser drops its caret, and the next key goes nowhere.
var keptCaret = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target, a = document.activeElement;
  keptCaret = t && t.contains && a && a.closest('[hx-preserve]') && t.contains(a) && a.matches('input:not([type]), input[type="text"], textarea')
    ? { field: a, from: a.selectionStart, to: a.selectionEnd } : null;
});
document.addEventListener('htmx:afterSettle', function () {
  var c = keptCaret;
  keptCaret = null;
  if (!c || !c.field.isConnected) return;
  if (document.activeElement !== c.field) c.field.focus({ preventScroll: true });
  c.field.setSelectionRange(c.from, c.to);
});

// The other forms open in that panel (rename, add a folder) keep what was
// typed or chosen when one of them is sent.
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target, cfg = e.detail.requestConfig;
  window.iamOpenForms = t && t.hasAttribute && t.hasAttribute('data-keep-focus')
    ? Array.prototype.filter.call(t.querySelectorAll('details[open][data-busy-open]'), function (d) {
      return d.querySelector(':scope > summary[id]') && !(cfg && cfg.elt && d.contains(cfg.elt));
    }).map(function (d) {
      return {
        summary: d.querySelector(':scope > summary[id]').id,
        fields: Array.prototype.map.call(d.querySelectorAll('input[id], select[id], textarea[id]'), function (f) { return [f.id, f.value]; })
      };
    })
    : null;
  // So does text in a field that is always there: a message to one session is
  // not lost when another one gets its own.
  window.iamDrafts = window.iamOpenForms
    ? Array.prototype.filter.call(t.querySelectorAll('form input[id], form textarea[id]'), function (f) {
      return f.type !== 'hidden' && f.type !== 'checkbox' && f.value !== f.defaultValue &&
        !f.closest('details[data-busy-open]') && !(cfg && cfg.elt && cfg.elt !== t && cfg.elt.contains(f));
    }).map(function (f) { return [f.id, f.value]; })
    : null;
});
document.addEventListener('htmx:afterSwap', function () {
  (window.iamDrafts || []).forEach(function (f) {
    var el = document.getElementById(f[0]);
    // A field that is off now cannot be sent or emptied: text in it would hold every refresh.
    if (!el || el.disabled) return;
    el.value = f[1];
    // Its session may have gone to the folded Idle list meanwhile: show the text.
    for (var d = el.closest('details'); d; d = d.parentElement.closest('details')) d.open = true;
  });
  window.iamDrafts = null;
  (window.iamOpenForms || []).forEach(function (o) {
    var s = document.getElementById(o.summary);
    if (!s) return; // its form is not needed any more
    s.parentElement.open = true;
    o.fields.forEach(function (f) {
      var el = document.getElementById(f[0]);
      if (el) el.value = f[1];
    });
  });
  window.iamOpenForms = null;
});
// data-keep-choices: a panel with several forms whose other forms keep also the
// boxes, radios and selects that were changed: text that stays beside choices that
// went back would be sent with them. A select that loads its form (hx-get) goes
// with that form.
function choicesIn(root) {
  return Array.prototype.filter.call(root.querySelectorAll('form[hx-post] select[name], form[hx-post] input[type="checkbox"], form[hx-post] input[type="radio"]'), function (f) {
    return !f.hasAttribute('hx-get');
  });
}
function sameChoice(f, c) {
  return f.form.getAttribute('hx-post') === c.form && f.name === c.name && (f.type === 'select-one' || f.value === c.value);
}
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target, cfg = e.detail.requestConfig;
  window.iamChoices = null;
  if (!t || !t.hasAttribute || !t.hasAttribute('data-keep-choices')) return;
  window.iamChoices = choicesIn(t).filter(function (f) {
    if (cfg && cfg.elt && cfg.elt.contains(f)) return false;
    if (f.type !== 'select-one') return f.checked !== f.defaultChecked;
    var o = f.options[f.selectedIndex];
    return o && !o.defaultSelected;
  }).map(function (f) { return { form: f.form.getAttribute('hx-post'), name: f.name, value: f.value, checked: f.checked }; });
});
document.addEventListener('htmx:afterSwap', function () {
  var kept = window.iamChoices;
  window.iamChoices = null;
  if (!kept || !kept.length) return;
  choicesIn(document).forEach(function (f) {
    var c = kept.find(function (k) { return sameChoice(f, k); });
    if (!c || f.disabled) return;
    if (f.type !== 'select-one') f.checked = c.checked;
    else if (Array.prototype.some.call(f.options, function (o) { return o.value === c.value; })) f.value = c.value;
  });
});
// Closing such a form drops what was not sent: an edited field in a closed
// form would keep the list from refreshing with nothing to see.
document.addEventListener('toggle', function (e) {
  var d = e.target;
  if (!d.open && d.matches && d.matches('.t-srow-title')) d.querySelector('form').reset();
}, true);
// Escape closes such a form.
document.addEventListener('keydown', function (e) {
  var d = e.key === 'Escape' && e.target.closest && e.target.closest('.t-srow-title[open]');
  if (!d) return;
  d.open = false;
  d.querySelector('summary').focus();
});

// A link to "Repos & routing" of a project page: that part loads after the
// page, and so do the parts above it, so the browser cannot jump there itself.
// Each arrival brings it back into view until the person moves the page.
if (location.hash === '#routes-h') {
  var iamToRoutes = true;
  ['wheel', 'touchmove', 'keydown', 'pointerdown'].forEach(function (name) {
    document.addEventListener(name, function () { iamToRoutes = false; }, { passive: true });
  });
  document.addEventListener('htmx:afterSettle', function () {
    var el = iamToRoutes && document.getElementById('routes-h');
    if (el) el.scrollIntoView({ block: 'start' });
  });
}

// data-open-by-link: a link to a card (#run-defaults) opens the form folded in it.
function openByLink() {
  var card = location.hash.length > 1 && document.getElementById(location.hash.slice(1));
  var fold = card && card.querySelector('details[data-open-by-link]');
  if (!fold || fold.open) return;
  fold.open = true;
  card.scrollIntoView({ block: 'start' });
}
document.addEventListener('DOMContentLoaded', openByLink);
window.addEventListener('hashchange', openByLink);
document.addEventListener('htmx:afterSettle', function (e) { if (e.detail.target === document.body) openByLink(); });

// data-keep-open: <details> that must stay open through a self-swap (the
// sessions page's Idle panel and its rows), without pausing the refresh.
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  window.iamOpen = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('details[open][data-keep-open][id]'), function (d) { return d.id; })
    : null;
  // The new part arrives closed: the page gets short for a moment, and the
  // browser scrolls up. A swap of the whole page keeps its own scroll.
  window.iamOpenScroll = t && t !== document.body && window.iamOpen && window.iamOpen.length ? window.scrollY : null;
});
document.addEventListener('htmx:afterSwap', function () {
  (window.iamOpen || []).forEach(function (id) {
    var d = document.getElementById(id);
    if (d) d.open = true;
  });
  if (window.iamOpenScroll !== null && window.iamOpenScroll !== undefined) window.scrollTo(window.scrollX, window.iamOpenScroll);
  window.iamOpen = window.iamOpenScroll = null;
});
// details[data-detail]: a line of the Sessions page. Its details are asked for when
// it is opened; the address keeps the line that the person opened last (?s=).
document.addEventListener('toggle', function (e) {
  var d = e.target;
  if (!d.open || !d.matches || !d.matches('details[data-detail]')) return;
  var box = d.querySelector(':scope > [data-detail-box]');
  if (box && (!box.childElementCount || box.querySelector(':scope > .t-form-error'))) htmx.trigger(box, 'open-detail'); // never came
}, true);
document.addEventListener('click', function (e) {
  var line = e.target.closest && e.target.closest('details[data-detail] > summary');
  if (!line) return;
  var d = line.parentElement, url = new URL(location.href);
  if (!d.open) { // it opens now
    url.searchParams.set('s', d.dataset.detail);
    var shown = d.querySelector('.t-sdet-in');
    if (shown) htmx.trigger(shown, 'fresh-refresh'); // it was closed for a while
  } else if (url.searchParams.get('s') === d.dataset.detail) url.searchParams.delete('s');
  history.replaceState(history.state, '', url);
});
// data-keep-scroll: a scroll box, such as a log read half-way, stays where it was
// when it is redrawn, or moved with an opened line (hx-preserve).
var keptScroll = [];
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  keptScroll = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('[data-keep-scroll][id]'), function (b) { return [b.id, b.scrollTop]; })
    : [];
});
document.addEventListener('htmx:afterSwap', function () {
  keptScroll.forEach(function (s) {
    var b = document.getElementById(s[0]);
    if (b) b.scrollTop = s[1];
  });
  keptScroll = [];
});
// data-keep-fold: a <details> that comes open and that the person closed stays
// closed through a swap of the list around it.
var keptFolds = [];
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target;
  keptFolds = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('details[data-keep-fold][id]:not([open])'), function (d) { return d.id; })
    : [];
});
document.addEventListener('htmx:afterSwap', function () {
  keptFolds.forEach(function (id) {
    var d = document.getElementById(id);
    if (d) d.open = false;
  });
  keptFolds = [];
});
// data-keep-place: a live list that grows above what the person reads. After the
// swap the page is scrolled so that the same line is where it was. A field that
// somebody types in counts first; without one in view the list keeps its place
// only once its top has left the screen, so at the top new lines show. Read below the
// list, with no line of it in view, its lower edge stays where it was.
// Every card that refreshes itself, with the attribute or not, keeps a field in use and
// an opened form (data-busy-open) in place: on a phone the form left the screen when
// a card above it grew, before anything could be pressed.
var keptPlace = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var t = e.detail.target, a = document.activeElement, cfg = e.detail.requestConfig;
  keptPlace = null;
  if (!t || !t.hasAttribute) return;
  if (holdRows(t, e.detail)) { e.detail.shouldSwap = false; return; }
  var list = t.hasAttribute('data-keep-place');
  if (!list && !(cfg && cfg.elt === t && cfg.verb === 'get')) return;
  var bar = document.querySelector('.t-top');
  var header = bar ? Math.max(0, bar.getBoundingClientRect().bottom) : 0;
  var seen = function (el) {
    if (el.closest('details:not([open])')) return null; // folded, but Chromium still gives it a size
    var r = el.getBoundingClientRect();
    return r.height && r.bottom > header && r.top < window.innerHeight ? [el.id, r.top] : null;
  };
  var focused = a && a.id && a.matches('input, textarea, select') ? seen(a) : null;
  var inUse = focused || Array.prototype.map.call(document.querySelectorAll('details[open][data-busy-open] > summary[id]'), seen).find(Boolean);
  if (inUse) { keptPlace = [inUse]; return; }
  if (!list) return;
  // A hidden list has no place yet, so there is no line of it to keep.
  if (window.scrollY < 1 || t.hidden || t.getBoundingClientRect().top >= header) return;
  keptPlace = Array.prototype.map.call(t.querySelectorAll('li[id]'), seen).filter(Boolean);
  if (!keptPlace.length && t.id) keptPlace = [[t.id, t.getBoundingClientRect().bottom, true]];
});
document.addEventListener('htmx:afterSwap', function () {
  restoreDrafts(); // unsent text makes its row taller: before the measuring
  // A line can move by itself (a session that woke up goes to the top): the one
  // that moved least tells how far the page did.
  var moved = (keptPlace || []).map(function (p) {
    var el = document.getElementById(p[0]);
    return el && !el.closest('details:not([open])') ? { el: el, by: el.getBoundingClientRect()[p[2] ? 'bottom' : 'top'] - p[1] } : null;
  }).filter(Boolean).sort(function (x, y) { return Math.abs(x.by) - Math.abs(y.by); });
  keptPlace = null;
  if (!moved.length || Math.abs(moved[0].by) < 1) return;
  var box = scrollerOf(moved[0].el);
  if (box) box.scrollBy(0, moved[0].by);
});
// data-hold-rows="<poll event>": while the list is on the screen, that poll adds,
// removes and sorts no line, so nothing moves under the reader. It updates the cells
// of the lines that are there, the parts marked data-live-cell and what is folded
// away. Other changes wait: the [data-show-held] button in the list says so and shows
// them, as does the freshness dot. Off the screen the list is redrawn as usual.
// holdRows says whether it did this in place of the swap.
function holdRows(list, detail) {
  var by = detail.requestConfig && detail.requestConfig.triggeringEvent;
  if (!by || by.type !== list.dataset.holdRows || !detail.shouldSwap || !onScreen(list)) return false;
  var next = new DOMParser().parseFromString(detail.serverResponse, 'text/html').getElementById(list.id);
  if (!next) return false;
  var button = list.querySelector('[data-show-held]');
  if (!button) return false;
  // Whatever holds the focus stays, or the keyboard would start from the top again.
  var put = function (old, now) {
    if (old.outerHTML === now.outerHTML || old.contains(document.activeElement)) return;
    now = document.importNode(now, true);
    old.replaceWith(now);
    htmx.process(now);
  };
  list.querySelectorAll('[data-live-cell][id]').forEach(function (old) {
    var now = next.querySelector('#' + CSS.escape(old.id));
    if (now) put(old, now);
  });
  list.querySelectorAll('details[id]').forEach(function (old) {
    var now = next.querySelector('#' + CSS.escape(old.id));
    if (!now) return;
    if (old.open) { // read now: only its count and price change
      old.querySelector(':scope > summary').innerHTML = now.querySelector(':scope > summary').innerHTML;
      return;
    }
    old.querySelectorAll(':scope > :not(summary)').forEach(function (part) { part.remove(); });
    Array.from(now.children).forEach(function (part) {
      if (part.tagName === 'SUMMARY') old.querySelector(':scope > summary').innerHTML = part.innerHTML;
      else { part = document.importNode(part, true); old.append(part); htmx.process(part); }
    });
    // A session that ended stays where it is read, and so not in the fold too.
    old.querySelectorAll('li[id]').forEach(function (row) {
      if (list.querySelector('#' + CSS.escape(row.id)) !== row) row.remove();
    });
  });
  list.querySelectorAll('li[id]').forEach(function (old) {
    var now = next.querySelector('#' + CSS.escape(old.id));
    if (!now || old.children.length !== now.children.length) return;
    Array.from(now.children).forEach(function (cell, i) { put(old.children[i], cell); });
  });
  var ids = function (root, what) { return Array.from(root.querySelectorAll(what), function (el) { return el.id; }); };
  var here = ids(list, 'li[id]');
  var fresh = ids(next, 'li[id]').filter(function (id) { return here.indexOf(id) < 0; }).length;
  var parts = 'li[id], details[id]';
  button.hidden = ids(list, parts).join() === ids(next, parts).join();
  button.textContent = fresh ? '+' + fresh + ' new' : 'update';
  var said = list.querySelector('[data-held-said]'), say = button.hidden ? '' : (fresh ? fresh + ' new, ' : 'changed, ') + 'the list is not updated yet';
  if (said && said.textContent !== say) said.textContent = say;
  var dot = list.querySelector('.t-fresh');
  if (dot) dot.dataset.seen = String(Date.now());
  return true;
}
document.addEventListener('click', function (e) {
  var button = e.target.closest && e.target.closest('[data-show-held]');
  var list = button && button.closest('[data-hold-rows]');
  if (!list) return;
  var head = list.querySelector('h2[tabindex]'); // the button goes away
  if (head) head.focus({ preventScroll: true });
  htmx.trigger(list, 'fresh-refresh');
});
// What to scroll to move el on the screen: a box around it that scrolls by itself,
// such as the side sheet, else the page. null: it stands in a part that stays when
// the page scrolls, and nothing around it can.
function scrollerOf(el) {
  for (var p = el.parentElement; p && p !== document.body; p = p.parentElement) {
    var css = getComputedStyle(p);
    if (/auto|scroll/.test(css.overflowY) && p.scrollHeight > p.clientHeight) return p;
    if (/fixed|sticky/.test(css.position)) return null;
  }
  return window;
}
// The same for a part that is redrawn out of band.
var iamOobOpen = [], iamOobScroll = [];
document.addEventListener('htmx:oobBeforeSwap', function (e) {
  var t = e.detail.target;
  iamOobOpen = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('details[open][data-keep-open][id]'), function (d) { return d.id; })
    : [];
  // data-keep-scroll: a scroll box in it stays where it was.
  iamOobScroll = t && t.querySelectorAll
    ? Array.prototype.map.call(t.querySelectorAll('[data-keep-scroll][id]'), function (b) { return [b.id, b.scrollTop]; })
    : [];
});
document.addEventListener('htmx:oobAfterSwap', function () {
  iamOobOpen.forEach(function (id) {
    var d = document.getElementById(id);
    if (d) d.open = true;
  });
  iamOobOpen = [];
  iamOobScroll.forEach(function (s) {
    var b = document.getElementById(s[0]);
    if (b) b.scrollTop = s[1];
  });
  iamOobScroll = [];
});
// The cards of a task page come in groups (task/views/parts.templ). htmx places
// the cards of an answer by id, also after the group itself has left the page:
// another task may be open there by then (the detail column, a link, Back), and
// its places have the same ids. Such an answer is dropped. The listener sits on
// the group, because an event of a removed element does not reach the document.
var newerParts = []; // cards that a push has refreshed since the group was asked for
document.addEventListener('htmx:beforeSend', function (e) {
  var group = e.detail.requestConfig.elt;
  var ids = group.getAttribute('hx-select-oob');
  if (!ids || group.iamGuarded) return;
  group.iamGuarded = true; // a property: a page kept for Back does not carry it
  group.addEventListener('htmx:beforeSwap', function (ev) {
    if (ev.target !== group) return;
    if (!group.isConnected) { ev.detail.shouldSwap = false; return; }
    var awake = ids.split(',').map(function (id) { return document.querySelector(id); }).filter(function (card) {
      return card && card.hasAttribute('hx-get');
    });
    group.iamAwake = awake.map(function (card) { return card.id; });
    newerParts = awake.filter(function (card) {
      return !card.hasAttribute('data-part-empty') || cardsLoading.has(card);
    });
    queueMicrotask(function () { newerParts = []; }); // the swap is done by then
  });
});
document.addEventListener('htmx:oobBeforeSwap', function (e) {
  if (newerParts.indexOf(e.detail.target) >= 0) e.detail.shouldSwap = false;
});

// The button that opened a dialog may have been redrawn meanwhile: the browser
// then has nowhere to return the focus to. close does not bubble, so capture.
document.addEventListener('close', function (e) {
  var a = document.activeElement;
  if (e.target.tagName !== 'DIALOG' || (a !== document.body && !e.target.contains(a))) return;
  var b = document.querySelector('[data-dialog-open="' + e.target.id + '"]');
  if (b) b.focus();
}, true);

// Approval cards (runner session page) are redrawn out of band when a request
// arrives or is settled. Ignore taps for a moment: a card that moved up could
// put another Allow under the finger.
['htmx:oobAfterSwap', 'htmx:afterSwap'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var t = e.detail.target;
    var panel = document.getElementById('runner-session-approvals');
    if (!panel || !t || t.id !== 'runner-session-approvals') return;
    panel.style.pointerEvents = 'none';
    setTimeout(function () { panel.style.pointerEvents = ''; }, 600);
  });
});

// One answer at a time: each one redraws the whole panel, so a second card answered
// meanwhile would lose its place, and with it the word that its answer was refused or
// never came. All buttons are off until the first answer is back. The mark is what htmx
// looks for when it saves a page for Back: it keeps no button off that carries it.
//
// A live update that comes meanwhile would do the same to the first one and bring buttons
// that work. It is held back, and the page asks for the panel again after the answer.
var answering = null; // the form of the panel whose request is on its way
var panelHeld = false; // the panel is older than the page has told the server
var answered = ''; // the id of the card, or the Retry form, sent last: a word that it failed stays in the next panels
var noAnswer = false; // no answer came for it. Else the word, when there is one, is a refusal by the server
function approvalPanel(elt) { return elt && elt.matches && elt.matches('form') && elt.closest('#runner-session-approvals'); }
['htmx:beforeRequest', 'htmx:afterRequest'].forEach(function (name) {
  document.addEventListener(name, function (e) {
    var form = e.detail.requestConfig.elt;
    var panel = approvalPanel(form);
    if (!panel) return;
    answering = name === 'htmx:beforeRequest' ? form : null;
    answered = answering ? '' : form.id;
    noAnswer = !e.detail.successful;
    panel.querySelectorAll('button[name="decision"]').forEach(function (b) {
      b.disabled = !!answering;
      b.toggleAttribute('data-disabled-by-htmx', b.disabled);
    });
    var page = document.getElementById('runner-session');
    // Later: the word that no answer came is written after this event.
    if (!answering && panelHeld && page) setTimeout(function () { htmx.trigger(page, 'fresh-refresh'); });
  });
});
document.addEventListener('htmx:oobBeforeSwap', function (e) {
  var panel = e.detail.target;
  if (panel.id !== 'runner-session-approvals') return;
  if (answering && answering.isConnected) {
    e.detail.shouldSwap = false;
    panelHeld = true;
    return;
  }
  panelHeld = false;
  if (answered) keepWord(panel, e.detail.fragment.querySelector('#' + panel.id));
});
// Until the next answer. A refusal stays also when its card is gone, as the server shows it:
// below the head. That no answer came says nothing once the card has no buttons any more.
function keepWord(from, to) {
  var of = function (panel) { return panel.querySelector('#' + CSS.escape(answered)); };
  var said = (of(from) || from).querySelector(':scope > .t-form-error');
  var card = of(to);
  if (!said || (card || to).querySelector(':scope > .t-form-error') || (noAnswer && !(card && card.querySelector('button')))) return;
  var word = said.cloneNode(true);
  if (word.id && to.querySelector('#' + CSS.escape(word.id))) word.removeAttribute('id');
  if (card) card.prepend(word); else to.firstElementChild.after(word);
}
document.addEventListener('htmx:configRequest', function (e) {
  if (panelHeld && e.detail.elt.id === 'runner-session') e.detail.parameters.cards = ''; // else the server says "unchanged"
});

// A row that goes away gives its place to the next one, so the second click of a
// double click would act on that one too. Once a remove button (hx-delete, or
// data-removes-row where the row goes by another request) has sent its request,
// a click on such a button where the pressed one was does nothing for 600 ms;
// each such click starts the time again. A request that failed moved nothing and
// may be tried again at once. Clicks from the keyboard (detail 0) are let through.
var removesRow = '[hx-delete], [data-removes-row]';
var pressedRemove = null; // the button clicked last and its place
var sentRemove = null; // its place and the time, once the request is on its way
document.addEventListener('click', function (e) {
  var button = e.detail && e.target.closest && e.target.closest(removesRow);
  if (!button) return;
  var now = performance.now();
  var r = sentRemove && now - sentRemove.at <= 600 ? sentRemove.rect : null;
  // Pixels the second click may miss the button by: rows are close to each other,
  // so a mouse gets almost none.
  var near = window.matchMedia('(pointer: coarse)').matches ? 8 : 2;
  if (r && e.clientX >= r.left - near && e.clientX <= r.right + near && e.clientY >= r.top - near && e.clientY <= r.bottom + near) {
    sentRemove.at = now;
    e.preventDefault();
    e.stopImmediatePropagation();
    return;
  }
  pressedRemove = { button: button, rect: button.getBoundingClientRect() };
}, true);
document.addEventListener('htmx:beforeRequest', function (e) {
  var p = pressedRemove;
  // The request is the button's own or that of the form it submits.
  // A card that reads itself again (GET) is not the button's doing.
  if (!p || e.detail.requestConfig.verb === 'get' || !(e.detail.elt === p.button || e.detail.elt.contains(p.button))) return;
  pressedRemove = null;
  sentRemove = { elt: e.detail.elt, rect: p.rect, at: performance.now() };
});
document.addEventListener('htmx:afterRequest', function (e) {
  if (sentRemove && sentRemove.elt === e.detail.elt && !e.detail.successful) sentRemove = null;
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

// data-autofocus: after the Access page (or the page that connects a computer,
// after an error) swaps its code area, focus goes to
// the element the server marked: the Approve button of a found request (so
// Enter approves and Tab + Enter denies), or the code field after an error or
// an answer (cleared, ready for the next code). The caret goes to the end of
// the field (selecting would make the next key wipe a code that was only
// mistyped). Focus never scrolls by itself; an answer is scrolled into view
// under the sticky bar, a found request keeps its Approve button visible.
// The first paint marks nothing, so a phone keyboard does not pop up.
document.addEventListener('htmx:afterSettle', function (e) {
  var t = e.detail && e.detail.target;
  if (!t || (t.id !== 'access-code' && t.id !== 'hooklogin-panel')) return;
  iamCodeLast = '';
  var f = t.querySelector('[data-autofocus]');
  if (!f) return;
  f.focus({ preventScroll: true });
  if (t.id === 'hooklogin-panel') f.select(); // the wrong code stays: the next one replaces it
  else if (f.tagName === 'INPUT') f.setSelectionRange(f.value.length, f.value.length);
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

// The bars of the spend chart: the arrow keys choose the next bar. The focus
// goes there first, so the new card gives it back to the same bar (data-keep-focus).
document.addEventListener('keydown', function (e) {
  var step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
  var bar = step && !e.altKey && !e.ctrlKey && !e.metaKey && e.target.closest && e.target.closest('.t-spend-bar');
  if (!bar) return;
  e.preventDefault();
  var next = step < 0 ? bar.previousElementSibling : bar.nextElementSibling;
  if (!next) return;
  next.focus();
  next.click();
});
// Says the bar the person chose. The line lives outside the card, which is
// replaced; a refresh by itself says nothing.
document.addEventListener('htmx:afterSwap', function (e) {
  var by = e.detail.requestConfig && e.detail.requestConfig.elt;
  var line = document.getElementById('project-spend-said');
  if (!line || !by || !by.id || by.id.indexOf('pchart-') !== 0) return;
  var said = document.querySelector('#project-spend-chart [data-spend-said]');
  if (said) line.textContent = said.textContent.replace(/\s+/g, ' ').trim();
});

// data-own-tz: the card shows days and hours in the person's time zone, which
// only the browser knows.
document.addEventListener('htmx:configRequest', function (e) {
  if (!e.detail.elt.closest || !e.detail.elt.closest('[data-own-tz]')) return;
  e.detail.headers['X-Timezone'] = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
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
  var parent = host.parentElement;
  var before = host.previousElementSibling;
  htmx.ajax('GET', host.getAttribute('hx-get'), {
    source: host, target: host, swap: host.getAttribute('hx-swap') || 'outerHTML'
  }).then(function () { focusLoaded(host, before ? before.nextElementSibling : parent.firstElementChild); })
    .catch(function () {}); // htmx:sendError has already put the line back
});
// focusLoaded: the RETRY button that had the focus is gone with the failure line,
// so the keyboard goes on at the block that came. Not when the person went elsewhere.
// inPlace is what stands where the placeholder was: not every block has an id.
function focusLoaded(host, inPlace) {
  var at = document.activeElement;
  if (at && at !== document.body) return;
  var block = host.isConnected ? host : document.getElementById(host.id);
  // A group of blocks goes away once it has answered: the first of them.
  var ids = !block && host.getAttribute('hx-select-oob');
  if (ids) block = document.querySelector(ids);
  block = block || inPlace;
  if (!block || block.querySelector('[data-lazy-retry]')) return;
  if (!block.hasAttribute('tabindex')) {
    block.tabIndex = -1;
    block.addEventListener('blur', function () { block.removeAttribute('tabindex'); }, { once: true });
  }
  block.focus({ preventScroll: true });
}

// --- Text typed and not sent survives leaving the page -----------------------
// input[data-draft]: Back, a reload or another page and return bring the text
// again, in this tab only (sessionStorage), until it is sent or deleted.
function draftKey(f) { return 'draft:' + f.id; }
document.addEventListener('input', function (e) {
  if (!e.target.matches || !e.target.matches('[data-draft]')) return;
  try {
    if (e.target.value) sessionStorage.setItem(draftKey(e.target), e.target.value);
    else sessionStorage.removeItem(draftKey(e.target));
  } catch (err) { /* storage is full or off: the field works as before */ }
});
// data-draft-holder: the hidden place of such text in a row that has no form
// (its session cannot receive messages). It shows only with text in it, and does
// not hold the refresh of the list, so it opens a folded row only once.
var shownDrafts = {};
function restoreDrafts() {
  document.querySelectorAll('[data-draft]').forEach(function (f) {
    var holder = f.closest('[data-draft-holder]');
    if (!f.value) {
      try { f.value = sessionStorage.getItem(draftKey(f)) || ''; } catch (err) { /* as above */ }
    } else if (!holder) return;
    if (holder) holder.hidden = !f.value && document.activeElement !== f;
    if (holder && shownDrafts[f.id]) return;
    shownDrafts[f.id] = !!(holder && f.value);
    // The list waits while a field holds unsent text, so the text must be in sight.
    for (var d = f.value && f.closest('details:not([open])'); d; d = d.parentElement.closest('details:not([open])')) d.open = true;
  });
}
// The field of a line that is not opened yet comes with its details: a page that
// opens shows the lines this tab has text for.
function openDraftLines() {
  document.querySelectorAll('details[data-detail]:not([open])').forEach(function (d) {
    try { if (!sessionStorage.getItem('draft:smsg-' + d.dataset.detail)) return; } catch (err) { return; }
    for (var up = d; up; up = up.parentElement.closest('details:not([open])')) up.open = true;
  });
}
document.addEventListener('DOMContentLoaded', openDraftLines);
document.addEventListener('htmx:historyRestore', openDraftLines);
document.addEventListener('htmx:afterSettle', function (e) { if (e.detail.target === document.body) openDraftLines(); });
document.addEventListener('DOMContentLoaded', restoreDrafts);
document.addEventListener('htmx:historyRestore', restoreDrafts);
document.addEventListener('htmx:afterSwap', restoreDrafts); // a list that came anew brings empty fields
// The message was taken, but the person has left the page: no answer is swapped in there.
document.addEventListener('htmx:beforeRequest', function (e) {
  var form = e.detail.elt;
  if (form.tagName !== 'FORM') return;
  var sent = e.detail.requestConfig.parameters || {};
  form.querySelectorAll('[data-draft]').forEach(function (f) {
    var key = draftKey(f);
    var text = sent[f.name];
    e.detail.xhr.addEventListener('load', function () {
      if (this.status < 200 || this.status > 299) return;
      try { if (sessionStorage.getItem(key) === text) sessionStorage.removeItem(key); } catch (err) { /* as above */ }
    });
  });
});
// Before the answer is swapped in: it brings a new, empty field.
document.addEventListener('htmx:beforeSwap', function (e) {
  var form = e.detail.requestConfig && e.detail.requestConfig.elt;
  if (e.detail.isError || !form || form.tagName !== 'FORM') return;
  var sent = (e.detail.requestConfig.parameters || {});
  form.querySelectorAll('[data-draft]').forEach(function (f) {
    var text = sent[f.name];
    if (!text || f.value.indexOf(text) !== 0) return;
    var rest = f.value.slice(text.length).trim(); // typed on while the message was on its way
    try {
      if (rest) sessionStorage.setItem(draftKey(f), rest);
      else sessionStorage.removeItem(draftKey(f));
    } catch (err) { /* as above */ }
  });
});

// The placeholder of a block listens for "load" only: the events that refresh the
// block arrive with the block. So a block that failed to load would stay as it
// is until RETRY or a reload. A push about its task, or one that says that
// anything may have changed, asks for it again.
window.iamAskFailed = function (name) {
  if (!/^(gtd-changed|task-changed|task-panel|run-changed|spend-changed|tiers-changed)(-|$)/.test(name)) return;
  var id = (name.match(/-([0-9a-f]{24})$/) || [])[1];
  document.querySelectorAll('[data-lazy-retry]').forEach(function (btn) {
    var host = btn.closest('[hx-get]');
    if (!host || /from:body/.test(host.getAttribute('hx-trigger'))) return; // it hears the push itself
    var url = host.getAttribute('hx-get');
    // gtd-changed comes for every task there is; a task's own blocks have their own push.
    if (id ? url.indexOf(id) < 0 : name === 'gtd-changed' && url.indexOf('/tasks/') === 0) return;
    if (!cardsLoading.has(host)) {
      host.addEventListener('htmx:beforeSwap', keepFieldInPlace); // the same function is added once
      askAgain(host, name);
    } else if (performance.now() - cardsLoading.get(host) > 50) {
      latePushes.set(host, name); // that answer may be older than this change
    }
  });
};
// A block that comes back is taller than its failure line: the field somebody
// types in stays where it is on the screen.
function keepFieldInPlace() {
  var field = document.activeElement;
  if (!field || !field.matches('input, textarea, select')) return;
  var top = field.getBoundingClientRect().top;
  function back() {
    if (field !== document.activeElement) return;
    var now = field.getBoundingClientRect().top;
    var scroll = window.scrollY;
    window.scrollBy({ top: now - top, behavior: 'instant' });
    // A field in the sheet does not move with the page: leave the page alone then.
    if (field.getBoundingClientRect().top === now) window.scrollTo({ top: scroll, behavior: 'instant' });
  }
  queueMicrotask(back); // the swap is done by then
  setTimeout(back, 10); // and once more when the new blocks are laid out
}

// --- task tier: row link -> modal on a wide screen, page on a phone ---------
// The tier row of the task page is a plain link to /tasks/:id/tier (a full
// page). On a wide screen the click is taken over: the panel is loaded into
// the dialog named by data-tier-open and shown as a modal. On a phone, with a
// modifier key, or when anything is missing, the link works as a link.
// Closing the dialog empties its slot, so the hidden panel does not keep
// re-reading itself on every push of the task.
document.addEventListener('click', function (e) {
  var a = e.target.closest && e.target.closest('a[data-tier-open]');
  if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  if (!window.matchMedia('(min-width: 768px)').matches) return;
  var d = document.getElementById(a.getAttribute('data-tier-open'));
  if (!d || !d.showModal || !d.getAttribute('data-tier-src')) return;
  e.preventDefault();
  htmx.ajax('GET', d.getAttribute('data-tier-src'), { target: d.querySelector('#task-tier'), swap: 'outerHTML' }).then(function () {
    if (!d.open) d.showModal();
  });
});
// 'close' does not bubble, so listen in the capture phase.
document.addEventListener('close', function (e) {
  var d = e.target;
  if (!d || d.id !== 'task-tier-dialog') return;
  var slot = d.querySelector('#task-tier');
  if (slot) slot.outerHTML = '<div id="task-tier"></div>';
}, true);

// "show less" stands under a long text (.t-clip): when its start is above the
// screen, go back to it, or the reader ends up among the rows below. The click
// comes before the switch changes, from the keyboard too.
document.addEventListener('click', function (e) {
  var sum = e.target.closest && e.target.closest('.t-clip > details > summary');
  if (!sum || !sum.parentNode.open) return;
  var row = sum.closest('li');
  sum.parentNode.addEventListener('toggle', function () {
    if (row && row.getBoundingClientRect().top < 120) row.scrollIntoView({ block: 'start' });
  }, { once: true });
});

// A long text (.t-clip) is folded only when its end is really hidden: that depends
// on the width and on what its markdown became. 15 lines are shown, and 3 more are
// not worth a fold (foldLines and foldSlack in session_fold.go). The observer
// measures before the first paint and after every change of the width.
var clipped = new ResizeObserver(function (entries) {
  entries.forEach(function (entry) {
    var words = entry.target, box = words.closest('.t-clip'), height = words.offsetHeight;
    if (!box || !height) return;
    var hidden = Math.round(height / parseFloat(getComputedStyle(words.parentNode).lineHeight)) - 15;
    // The switch is about to go: the keyboard focus on it moves to the text, not to <body>.
    if (hidden <= 3 && box.querySelector('summary') === document.activeElement) {
      words.parentNode.tabIndex = -1;
      words.parentNode.focus({ preventScroll: true });
    }
    box.classList.toggle('t-clip-fits', hidden <= 3);
    box.querySelector('.t-clip-more').textContent = '+' + hidden + ' lines';
  });
});
function watchClips(root) {
  root.querySelectorAll('.t-clip-text > *').forEach(function (words) { clipped.observe(words); });
}
document.addEventListener('htmx:load', function (e) { watchClips(e.detail.elt || document); });
watchClips(document);

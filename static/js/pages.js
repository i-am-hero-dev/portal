// Answers bridge of task pages (internal/page): the agent's HTML runs in a
// sandboxed iframe (opaque origin) and talks to this script only by
// postMessage. The page holds no credential; this script saves with the
// owner's session. Nothing in a message is trusted except its two known
// shapes, and the page id and task key come from the iframe's own data-*
// attributes, never from the message, so a page can only write its own answers.
//
//   page -> here   {type: "iamhero.ready", fields: ["line-01"]}
//                  (fields: the ids the page has; optional)
//                  {type: "iamhero.answer", field: "line-01", value: "ok"}
//   here -> page   {type: "iamhero.answers", answers: {"line-01": "ok"}}
//                  (sent only as the reply to iamhero.ready, to that window)
(function () {
  'use strict';

  var FIELD = /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$/;
  var MAX_VALUE_BYTES = 4096; // the server enforces the same cap

  // frameFor returns the page iframe that owns window w, or null. event.source
  // is the real check: every sandboxed page has the origin "null", so the
  // origin alone identifies nothing.
  function frameFor(w) {
    if (!w) return null; // a closed window has no contentWindow either: never match null to null
    var frames = document.querySelectorAll('iframe[data-page-frame]');
    for (var i = 0; i < frames.length; i++) {
      if (frames[i].contentWindow === w) return frames[i];
    }
    return null;
  }

  function answersURL(frame) {
    return '/t/' + encodeURIComponent(frame.dataset.taskKey) + '/pages/' + encodeURIComponent(frame.dataset.pageId) + '/answers';
  }

  // status shows the line above the frame. It lives outside the frame, so the
  // page cannot fake it. failed drives the failure styling and makes the live
  // region assertive.
  function status(frame, text, failed) {
    var line = frame.parentElement && frame.parentElement.querySelector('[data-page-status]');
    if (!line) return;
    line.textContent = text;
    line.dataset.state = failed ? 'error' : 'ok';
    line.setAttribute('aria-live', failed ? 'assertive' : 'polite');
  }

  function reason(res) {
    var raw = res.headers.get('X-Error');
    return raw ? decodeURIComponent(raw.replace(/\+/g, ' ')) : 'request failed (' + res.status + ')';
  }

  function clock() {
    return new Date().toLocaleTimeString([], { hour12: false });
  }

  // MAX_FIELDS is the server's cap of answers per page: every distinct field a
  // page may legally have waits here, nothing is dropped silently. Failures
  // are tracked for every one of those fields too, so "saved" can never be
  // shown over an unsaved field; only the text of the line shows a single
  // example. Ids that are not valid fields share one entry, and fields beyond
  // the cap share another, so a flooding page cannot grow the list.
  var MAX_FIELDS = 2000;
  var INVALID_ID = '(invalid id)';
  var OVER_CAP = '(too many fields)';

  // Per frame: pending (field -> latest value, not sent yet), failed (field ->
  // reason, the last attempt did not work or the answer was refused here),
  // known (every field accepted so far, to hold the server's cap) and
  // sending (one request in flight). The line is always computed from these
  // three, so it says "saved" only when nothing is waiting and nothing failed.
  function state(frame) {
    if (!frame.pageState) frame.pageState = { pending: new Map(), failed: new Map(), known: new Set(), sending: false };
    return frame.pageState;
  }

  // report writes the line from the state.
  function report(frame) {
    var st = state(frame);
    if (st.failed.size > 0) {
      var first = st.failed.keys().next().value;
      // The count comes first: the line is one line high and may be cut at the end on a phone.
      var head = st.failed.size > 1 ? st.failed.size + ' answers' : first;
      var detail = st.failed.size > 1 ? ' (' + first + ': ' + st.failed.get(first) + ', …)' : ': ' + st.failed.get(first);
      var left = st.pending.size > 0 ? '; ' + st.pending.size + ' still saving' : '';
      status(frame, 'not saved: ' + head + detail + left, true);
    } else if (st.sending || st.pending.size > 0) {
      status(frame, st.pending.size > 0 ? 'saving… ' + st.pending.size + ' left' : 'saving…', false);
    } else {
      status(frame, 'saved ' + clock(), false);
    }
  }

  // refuse records an answer the page sent that cannot be saved (bad id, value
  // too big, too many fields), so the owner sees it instead of a false "saved".
  function refuse(frame, field, why) {
    var st = state(frame);
    var label = typeof field === 'string' && FIELD.test(field) ? field : INVALID_ID;
    if (!st.failed.has(label) && label !== INVALID_ID && st.failed.size >= MAX_FIELDS) label = OVER_CAP;
    st.failed.set(label, why);
    report(frame);
  }

  // save keeps the latest value of every field and sends one request at a
  // time, oldest field first. A page that floods messages for the same field
  // costs one pending entry; a new edit of a failed field retries it.
  function save(frame, field, value) {
    var st = state(frame);
    if (!st.known.has(field) && st.known.size >= MAX_FIELDS) {
      refuse(frame, field, 'too many fields on this page');
      return;
    }
    st.known.add(field);
    st.failed.delete(field);
    st.pending.set(field, value);
    if (st.sending) { report(frame); return; }
    drain(frame);
  }

  function drain(frame) {
    var st = state(frame);
    if (st.pending.size === 0) { st.sending = false; report(frame); return; }
    st.sending = true;
    var field = st.pending.keys().next().value;
    var value = st.pending.get(field);
    st.pending.delete(field);
    report(frame);
    // A newer edit of the same field may already wait in pending: it will be
    // sent next, so this attempt's failure must not mark the field failed.
    function fail(why) { if (!st.pending.has(field)) st.failed.set(field, why); }
    fetch(answersURL(frame), {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'HX-Request': 'true' }, // HX-Request makes the hub put the reason in X-Error
      body: JSON.stringify({ field: field, value: value, version: Number(frame.dataset.pageVersion) || 0 })
    }).then(function (res) {
      if (!res.ok) fail(reason(res));
    }).catch(function () {
      fail('no connection');
    }).then(function () { drain(frame); });
  }

  // fieldsOf returns the field ids a "ready" message reports, or null when it
  // reports none that can be used. More than the cap is no report at all: a cut
  // list would make the fields past the cut look gone.
  function fieldsOf(m) {
    if (!Array.isArray(m.fields)) return null;
    var ids = Array.from(new Set(m.fields.filter(function (f) { return typeof f === 'string' && FIELD.test(f); })));
    return ids.length <= MAX_FIELDS ? ids : null;
  }

  // reportFields tells the hub which fields the open version has, before the
  // answers are read, so an answer whose field is gone is not sent to the page.
  // A failure changes nothing for the owner: the answers are read all the same.
  function reportFields(frame, fields) {
    if (!fields || !fields.length || isOld(frame)) return Promise.resolve();
    return fetch(answersURL(frame).replace(/answers$/, 'fields'), {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'HX-Request': 'true' },
      body: JSON.stringify({ version: Number(frame.dataset.pageVersion) || 0, fields: fields })
    }).catch(function () {});
  }

  // isOld: the frame shows an earlier version, which is only for reading.
  function isOld(frame) { return frame.dataset.pageOld !== undefined; }

  function restore(frame, target, fields) {
    // The page is always answered, even when loading failed (with no
    // answers): the answer is also how the page knows it sits on its task,
    // where typing is saved, and must not show its "open from the task" strip.
    // "*" is the only possible target: an opaque origin cannot be named. The
    // message holds only this page's own answers.
    // Only answers to fields of the page's latest list go out, whatever came of
    // the report: an answer read before the hub has the list may be to a field
    // the page no longer has.
    function reply(answers) {
      var has = frame.pageReady.fields && new Set(frame.pageReady.fields);
      var known = Object.entries(answers || {}).filter(function (a) { return !has || has.has(a[0]); });
      target.postMessage({ type: 'iamhero.answers', answers: Object.fromEntries(known) }, '*');
    }
    var url = answersURL(frame) + (isOld(frame) ? '?v=' + encodeURIComponent(frame.dataset.pageVersion) : '');
    function read() {
      fetch(url, { credentials: 'same-origin', headers: { Accept: 'application/json', 'HX-Request': 'true' } }).then(function (res) {
        if (!res.ok) { status(frame, 'answers not loaded: ' + reason(res), true); reply({}); return null; }
        return res.json();
      }).then(function (data) {
        if (data) reply(data.answers);
      }).catch(function () {
        status(frame, 'answers not loaded: no connection', true);
        reply({});
      });
    }
    // A slow report must not keep the answers: after a second they are read
    // without it (the page would say that it is not open on its task), and once
    // more when it is in, for the fields only the report tells about.
    var early = setTimeout(function () { early = null; read(); }, 1000);
    reportFields(frame, fields).then(function () { clearTimeout(early); read(); });
  }

  // ready answers a page at most once a second, so a page repeating "ready"
  // does not make the hub read the answers over and over. The last one of a
  // second is answered when the second is over: it may name new fields.
  function ready(frame, target, m) {
    frame.pageReady = { target: target, fields: fieldsOf(m) };
    if (frame.pageReadyWaits) return;
    var wait = frame.pageRestoredAt ? frame.pageRestoredAt + 1000 - Date.now() : 0;
    function go() {
      frame.pageReadyWaits = false;
      frame.pageRestoredAt = Date.now();
      restore(frame, frame.pageReady.target, frame.pageReady.fields);
    }
    if (wait <= 0) { go(); return; }
    frame.pageReadyWaits = true;
    setTimeout(go, wait);
  }

  // The Pages panel refreshes itself on every change of the task
  // (task-changed): a comment, a status, a claim. That swap would close an
  // open page and reload its frame in the middle of answering. While a page
  // row is open the refresh is held, and it runs once the last open row is
  // closed. Only the panel's own refresh is held: its delete button targets
  // the panel but is its own request element, so unpublishing still works.
  document.addEventListener('htmx:beforeRequest', function (e) {
    var panel = e.detail && e.detail.elt;
    if (!panel || panel.id !== 'task-pages') return;
    if (!panel.querySelector('details.t-file[open]')) return;
    e.preventDefault();
    panel.dataset.refreshHeld = '1';
  });
  // An open list of versions holds nothing: it comes back open and up to date.
  document.addEventListener('htmx:beforeSwap', function (e) {
    var d = e.detail;
    if (!d || !d.target || d.target.id !== 'task-pages' || !d.serverResponse) return;
    d.target.querySelectorAll('details.t-page-vers[open]').forEach(function (fold) {
      d.serverResponse = d.serverResponse.replace('id="' + fold.id + '"', 'id="' + fold.id + '" open');
    });
  });
  // toggle does not bubble: listen in the capture phase.
  document.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!d || d.tagName !== 'DETAILS' || d.open) return;
    var panel = d.closest('#task-pages');
    if (!panel || panel.dataset.refreshHeld !== '1' || panel.querySelector('details.t-file[open]')) return;
    delete panel.dataset.refreshHeld;
    if (window.htmx) window.htmx.ajax('GET', panel.getAttribute('hx-get'), { source: panel, target: panel, swap: 'outerHTML' });
  }, true);

  window.addEventListener('message', function (e) {
    var frame = frameFor(e.source);
    if (!frame || e.origin !== 'null') return;
    var m = e.data;
    if (!m || typeof m !== 'object') return;
    if (m.type === 'iamhero.ready') {
      ready(frame, e.source, m);
      return;
    }
    if (m.type !== 'iamhero.answer') return;
    if (isOld(frame)) { status(frame, 'not saved: this view is read-only', true); return; }
    if (typeof m.field !== 'string' || !FIELD.test(m.field)) { refuse(frame, m.field, 'the page sent an invalid field id'); return; }
    if (typeof m.value !== 'string') { refuse(frame, m.field, 'the page sent a value that is not text'); return; }
    if (new TextEncoder().encode(m.value).length > MAX_VALUE_BYTES) { refuse(frame, m.field, 'value over ' + MAX_VALUE_BYTES + ' bytes'); return; }
    save(frame, m.field, m.value);
  });
})();

// Profile -> Push notifications (HERO-235). Drives the panel rendered by
// internal/push/views: register the service worker, ask for permission on a
// click only, subscribe with the server's VAPID key, store the subscription,
// and send a test. The panel is swapped after every change, which re-runs this
// script on the fresh markup; data-push-ready stops a second wiring.
(function () {
  var root = document.querySelector('[data-push]');
  if (!root || root.hasAttribute('data-push-ready')) return;
  root.setAttribute('data-push-ready', '');

  var q = function (sel) { return root.querySelector(sel); };
  var state = q('[data-push-state]');
  var msg = q('[data-push-msg]');
  var onBox = q('[data-push-on]');
  var offBox = q('[data-push-off]');
  var testBox = q('[data-push-test]');
  if (!state) return; // push is off on the server: the panel only explains

  // say shows a line under the buttons; an error is red and announced at once (role=alert).
  function say(text, isErr) {
    msg.textContent = text;
    msg.className = 'px-3 ' + (text ? 'pb-2 ' : '') + (isErr ? 't-form-error' : 'text-muted-foreground');
    msg.setAttribute('role', isErr ? 'alert' : 'status');
  }
  // The panel is replaced after every change, which would wipe the message and
  // drop keyboard focus. Both survive the swap here: reload() leaves a note that
  // the next init (on the fresh panel) shows and then focuses the heading.
  function remember(text, isErr) { window.heroPushNote = { text: text, isErr: isErr, at: Date.now() }; }
  var note = window.heroPushNote;
  window.heroPushNote = null;
  if (note && Date.now() - note.at < 10000) {
    if (note.text) say(note.text, note.isErr);
    root.querySelector('#push-h').focus();
  }
  // A busy button is not disabled: that would drop the keyboard focus. The click
  // handler ignores it instead.
  function busy(btn, on) { ['aria-busy', 'aria-disabled'].forEach(function (a) { if (on) btn.setAttribute(a, 'true'); else btn.removeAttribute(a); }); }
  function chip(text, cls) { state.textContent = text; state.className = 't-chip ' + cls; }
  function show(on, off, test) { onBox.hidden = !on; offBox.hidden = !off; testBox.hidden = !test; }

  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
    chip('UNSUPPORTED', 't-c-gray');
    q('[data-push-unsupported]').hidden = false;
    var none = q('[data-push-nodev]');
    if (none) none.hidden = true;
    return;
  }

  function bytes(b64) {
    var pad = '='.repeat((4 - (b64.length % 4)) % 4);
    var raw = atob((b64 + pad).replace(/-/g, '+').replace(/_/g, '/'));
    return Uint8Array.from(raw, function (c) { return c.charCodeAt(0); });
  }
  function hex(buf) {
    return Array.prototype.map.call(new Uint8Array(buf), function (b) { return ('0' + b.toString(16)).slice(-2); }).join('');
  }
  function api(method, path, body) {
    var init = { method: method, credentials: 'same-origin', headers: { 'Content-Type': 'application/json' } };
    // fetch rejects a GET or HEAD that carries a body.
    if (method !== 'GET' && method !== 'HEAD') init.body = JSON.stringify(body || {});
    return fetch(path, init);
  }
  function reload() {
    // The server re-renders the device list; this script runs again on it.
    return window.htmx.ajax('GET', '/push/panel', { target: '#push-panel', swap: 'outerHTML' });
  }
  function registration() {
    return navigator.serviceWorker.register('/sw.js').then(function () { return navigator.serviceWorker.ready; });
  }

  // refresh decides the state of THIS device: subscribed in the browser AND known to the server.
  function refresh() {
    if (Notification.permission === 'denied') {
      chip('BLOCKED', 't-s-amber');
      say('Notifications are blocked for this site in the browser settings.', true);
      var none = q('[data-push-nodev]');
      if (none) none.hidden = true;
      show(false, false, false);
      return Promise.resolve();
    }
    return registration().then(function (reg) { return reg.pushManager.getSubscription(); }).then(function (sub) {
      if (!sub) { chip('OFF', 't-c-gray'); show(true, false, false); return; }
      return crypto.subtle.digest('SHA-256', new TextEncoder().encode(sub.endpoint)).then(function (d) {
        var h = hex(d);
        var here = null;
        root.querySelectorAll('[data-push-hash]').forEach(function (li) {
          if (li.getAttribute('data-push-hash') === h) { here = li; }
        });
        if (!here) { chip('OFF', 't-c-gray'); show(true, false, false); return; }
        here.querySelector('[data-push-here]').hidden = false;
        chip('ON', 't-s-green');
        show(false, true, true);
      });
    }).catch(function () { chip('ERROR', 't-s-amber'); say('Could not reach the service worker. Try again.', true); show(true, false, false); });
  }

  function enable(btn) {
    say('');
    busy(btn, true);
    Notification.requestPermission().then(function (p) {
      if (p !== 'granted') { say('Permission was not granted.', true); return; }
      return registration().then(function (reg) {
        return reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(root.getAttribute('data-push-key')) });
      }).then(function (sub) {
        return api('POST', '/push/subscriptions', sub.toJSON()).then(function (r) {
          if (!r.ok) { sub.unsubscribe(); throw new Error('save'); }
          remember('Notifications are on for this device.');
          return reload();
        });
      });
    }).catch(function () { say('Could not turn notifications on. Try again.', true); }).then(function () { busy(btn, false); });
  }

  function disable(btn) {
    say('');
    busy(btn, true);
    registration().then(function (reg) { return reg.pushManager.getSubscription(); }).then(function (sub) {
      if (!sub) return;
      return api('DELETE', '/push/subscriptions', { endpoint: sub.endpoint }).then(function () { return sub.unsubscribe(); });
    }).then(function () { remember('Notifications are off for this device.'); return reload(); }).catch(function () { say('Could not turn notifications off. Try again.', true); }).then(function () { busy(btn, false); });
  }

  // waitForTest asks for the result at once, when the stream names this test and
  // after the stream was down. When the test must be over it asks a last time,
  // so a stored result is shown even if the stream never came back.
  // answered is told whether the server could be asked.
  function waitForTest(key, answered) {
    return new Promise(function (resolve, reject) {
      var event = 'settings-test-ready-' + key;
      var checking = false;
      var changed = false;
      var stopped = false;
      var last = false;
      var retry = null;
      var pause = 2000; // before asking again after no answer; doubles up to 30 s
      var timer = setTimeout(function () {
        last = true;
        timer = setTimeout(noResult, 15000); // the last request may hang
        check();
      }, 185000);
      function noResult() { finish({ text: 'No result came back. Try again.' }); }
      function finish(err, result) {
        if (stopped) return;
        stopped = true;
        clearTimeout(timer);
        clearTimeout(retry);
        document.body.removeEventListener(event, check);
        document.body.removeEventListener('settings-test-ready', check);
        if (err) reject(err);
        else resolve(result);
      }
      function again() {
        checking = false;
        if (changed) check();
        else if (last) noResult();
      }
      function check() {
        if (stopped) return;
        if (checking) { changed = true; return; }
        checking = true;
        changed = false;
        clearTimeout(retry);
        api('GET', '/push/test/' + encodeURIComponent(key)).then(function (r) {
          if (r.status >= 500 || r.status === 429) throw new Error('later'); // a restart, not the end of the test
          pause = 2000;
          if (!stopped) answered(true);
          if (r.status === 202) { again(); return; }
          if (!r.ok) { noResult(); return; }
          return r.json().then(function (result) { finish(null, result); });
        }).catch(function () {
          if (stopped) return;
          answered(false);
          if (!last) {
            retry = setTimeout(check, pause); // the event of this test may be gone already
            pause = Math.min(pause * 2, 30000);
          }
          again();
        });
      }
      document.body.addEventListener(event, check);
      document.body.addEventListener('settings-test-ready', check);
      check();
    });
  }

  // follow shows the test called key until its result is in.
  function follow(key, btn) {
    say('Sending test…');
    busy(btn, true);
    return waitForTest(key, function (ok) {
      say(ok ? 'Sending test…' : 'Sending test… The server does not answer now; the result shows here when it is back.');
    }).then(function (j) {
      if (j.gone) { remember(j.text, j.failed); return reload(); }
      say(j.text, j.failed);
    });
  }

  function test(btn) {
    say('Sending test…');
    busy(btn, true);
    api('POST', '/push/test').catch(function () {
      throw { text: 'No answer from the server. The test may not have been sent: try again.' };
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok || !j.key) throw { text: (j.error && j.error.message) || 'The test could not be sent. Try again.' };
        return follow(j.key, btn);
      });
    }).catch(testFailed).then(function () { busy(btn, false); });
  }
  function testFailed(err) { say((err && err.text) || 'Test failed.', true); }

  root.addEventListener('click', function (e) {
    var del = e.target.closest('[hx-delete]');
    if (del) remember('Device removed.'); // the htmx swap that follows re-runs this script
    var btn = e.target.closest('[data-push-action]');
    if (!btn || btn.hasAttribute('aria-busy')) return;
    var act = btn.getAttribute('data-push-action');
    if (act === 'on') enable(btn);
    else if (act === 'off') disable(btn);
    else if (act === 'test') test(btn);
  });

  var pending = root.getAttribute('data-push-pending');
  refresh().then(function () {
    if (!pending) return;
    var btn = q('[data-push-action="test"]');
    follow(pending, btn).catch(testFailed).then(function () { busy(btn, false); });
  });
})();

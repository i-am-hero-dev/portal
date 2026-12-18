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
  function remember(text) { window.heroPushNote = { text: text, at: Date.now() }; }
  var note = window.heroPushNote;
  window.heroPushNote = null;
  if (note && Date.now() - note.at < 10000) {
    if (note.text) say(note.text);
    root.querySelector('#push-h').focus();
  }
  function busy(btn, on) { btn.disabled = on; if (on) btn.setAttribute('aria-busy', 'true'); else btn.removeAttribute('aria-busy'); }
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
    return fetch(path, {
      method: method, credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
    });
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

  function test(btn) {
    say('');
    busy(btn, true);
    api('POST', '/push/test').then(function (r) {
      return r.json().then(function (j) {
        if (!r.ok) { say((j.error && j.error.message) || 'Test failed.', true); return; }
        var line = 'Sent to ' + j.sent + ' device(s)' + (j.failed ? ', ' + j.failed + ' failed' : '') + (j.gone ? ', ' + j.gone + ' expired and removed' : '') + '.';
        if (j.gone) { remember(line); return reload(); }
        say(line, j.sent === 0);
      });
    }).catch(function () { say('Test failed.', true); }).then(function () { busy(btn, false); });
  }

  root.addEventListener('click', function (e) {
    var del = e.target.closest('[hx-delete]');
    if (del) remember('Device removed.'); // the htmx swap that follows re-runs this script
    var btn = e.target.closest('[data-push-action]');
    if (!btn) return;
    var act = btn.getAttribute('data-push-action');
    if (act === 'on') enable(btn);
    else if (act === 'off') disable(btn);
    else if (act === 'test') test(btn);
  });

  refresh();
})();

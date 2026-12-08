// QR scanner for the "Approve a sign-in" page. iOS opens a scanned QR link in
// Safari, never in the installed web app, so a person signed in only in the
// app scans inside the app instead: this opens the camera in the page, reads
// the QR code and navigates to the approval page in the same window.
//
// Decoder: the browser's BarcodeDetector when it has one, else jsQR (vendored,
// Apache-2.0, loaded only then). Markup: see CodePage in
// internal/devicelogin/views/approve.templ ([data-scan] and its parts).
(function () {
  if (window.iamScan) return; // the page can be swapped in again by htmx; wire once

  var HEX32 = /^[0-9a-f]{32}$/;
  var stream = null;
  var timer = null;
  var detector = null;
  var lastBad = '';

  // target returns the path to go to for a scanned text, or '' when the text
  // is not an iamhero sign-in link: it must be a URL on this site's own origin
  // (https; plain http only on localhost for development) whose path is
  // /approve with exactly one query parameter, l=<32 lowercase hex>. Anything
  // else (another site, another path, extra parameters, a fragment) is
  // refused, so a printed QR cannot send the app anywhere else.
  function target(text, origin, hostname) {
    var u;
    try { u = new URL(String(text).trim()); } catch (e) { return ''; }
    var localDev = hostname === 'localhost' || hostname === '127.0.0.1';
    if (u.origin !== origin) return '';
    if (u.protocol !== 'https:' && !(u.protocol === 'http:' && localDev)) return '';
    if (u.pathname !== '/approve' || u.hash !== '' || u.username !== '' || u.password !== '') return '';
    var keys = Array.from(u.searchParams.keys());
    var l = u.searchParams.get('l') || '';
    if (keys.length !== 1 || keys[0] !== 'l' || !HEX32.test(l)) return '';
    return '/approve?l=' + l;
  }

  function parts() {
    var root = document.querySelector('[data-scan]');
    if (!root) return null;
    return {
      root: root,
      box: root.querySelector('[data-scan-box]'),
      video: root.querySelector('[data-scan-video]'),
      msg: root.querySelector('[data-scan-msg]'),
    };
  }

  function say(text) {
    var p = parts();
    if (p && p.msg) p.msg.textContent = text;
  }

  // stop releases the camera (the indicator light goes off) and ends the loop.
  function stop() {
    if (timer) { clearTimeout(timer); timer = null; }
    if (stream) { stream.getTracks().forEach(function (t) { t.stop(); }); stream = null; }
    var p = parts();
    if (p) {
      if (p.video) p.video.srcObject = null;
      if (p.box) p.box.hidden = true;
    }
  }

  // handle acts on one decoded text: go to the approval page, or say it is
  // not ours and keep scanning.
  function handle(text) {
    var path = target(text, location.origin, location.hostname);
    if (path) {
      stop();
      say('Opening the request…');
      location.assign(path);
      return true;
    }
    if (text !== lastBad) { lastBad = text; say('Not an iamhero sign-in code.'); }
    return false;
  }

  function loadJsQR() {
    if (window.jsQR) return Promise.resolve();
    return new Promise(function (resolve, reject) {
      var s = document.createElement('script');
      s.src = '/static/js/vendor/jsqr.min.js';
      s.onload = resolve;
      s.onerror = function () { reject(new Error('jsQR failed to load')); };
      document.head.appendChild(s);
    });
  }

  function decode(video, canvas) {
    if (detector) {
      return detector.detect(video).then(function (codes) { return codes.length ? codes[0].rawValue : ''; });
    }
    // jsQR works on pixels: downscale the frame so a phone camera stays fast.
    var w = Math.min(video.videoWidth, 480);
    var h = Math.round(video.videoHeight * (w / video.videoWidth));
    canvas.width = w;
    canvas.height = h;
    var ctx = canvas.getContext('2d', { willReadFrequently: true });
    ctx.drawImage(video, 0, 0, w, h);
    var r = window.jsQR(ctx.getImageData(0, 0, w, h).data, w, h, { inversionAttempts: 'dontInvert' });
    return Promise.resolve(r ? r.data : '');
  }

  function loop(p, canvas) {
    if (!stream) return;
    if (!p.video.isConnected) { stop(); return; } // the page was swapped away
    var next = function () { timer = setTimeout(function () { loop(p, canvas); }, 150); };
    if (p.video.readyState < 2 || !p.video.videoWidth) { next(); return; }
    decode(p.video, canvas).then(function (text) {
      if (text && handle(text)) return;
      next();
    }).catch(next); // a frame that fails to decode is not fatal
  }

  function open() {
    var p = parts();
    if (!p) return;
    stop();
    lastBad = '';
    say('');
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      say('This browser cannot open the camera here. Type the code instead.');
      return;
    }
    navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' }, audio: false }).then(function (s) {
      stream = s;
      detector = ('BarcodeDetector' in window) ? new window.BarcodeDetector({ formats: ['qr_code'] }) : null;
      return (detector ? Promise.resolve() : loadJsQR()).then(function () {
        p.video.srcObject = s;
        p.box.hidden = false;
        return p.video.play();
      });
    }).then(function () {
      loop(p, document.createElement('canvas'));
    }).catch(function (err) {
      stop();
      if (err && (err.name === 'NotAllowedError' || err.name === 'SecurityError')) {
        say('Camera access was denied. Allow it for this site in the browser or app settings, or type the code instead.');
      } else if (err && err.name === 'NotFoundError') {
        say('No camera found. Type the code instead.');
      } else {
        say('The camera could not be started. Type the code instead.');
      }
    });
  }

  document.addEventListener('click', function (e) {
    var t = e.target.closest ? e.target.closest('[data-scan-open], [data-scan-close]') : null;
    if (!t) return;
    if (t.hasAttribute('data-scan-open')) open(); else { stop(); say(''); }
  });
  // Never leave the camera on behind a hidden page or a page being swapped out.
  window.addEventListener('pagehide', stop);
  document.addEventListener('visibilitychange', function () { if (document.hidden) stop(); });
  document.addEventListener('htmx:beforeSwap', stop);

  window.iamScan = { target: target, handle: handle };
})();

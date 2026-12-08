// Task page, below 1280px: the right sheet is an overlay opened by the
// "SHEET" chip in the page header (HERO-250). Delegated, installed once, so it
// survives hx-boost body swaps. At >=1280px CSS shows the sheet in its column
// and hides the chip and the close button; nothing here runs then.
(function () {
  if (window.__taskSheetInit) return;
  window.__taskSheetInit = true;
  var opener = null;

  function page() { return document.querySelector('.t-task'); }
  function sheet() { return document.getElementById('task-sheet-wrap'); }
  function toggles() { return document.querySelectorAll('[data-sheet-toggle]'); }

  function setOpen(open) {
    var p = page(), s = sheet();
    if (!p || !s) return;
    if (open) {
      opener = document.activeElement;
      p.setAttribute('data-sheet-open', '');
      s.setAttribute('role', 'dialog');
      s.setAttribute('aria-modal', 'true');
      var x = s.querySelector('[data-sheet-close]');
      if (x) x.focus();
    } else {
      p.removeAttribute('data-sheet-open');
      s.removeAttribute('role');
      s.removeAttribute('aria-modal');
      if (opener && document.contains(opener)) opener.focus();
      opener = null;
    }
    toggles().forEach(function (b) { b.setAttribute('aria-expanded', open ? 'true' : 'false'); });
  }

  // The chip shows how many activity rows the sheet holds; empty = no count.
  function updateCount() {
    var s = sheet();
    if (!s) return;
    var n = s.querySelectorAll('.t-ev').length;
    toggles().forEach(function (b) {
      var c = b.querySelector('[data-sheet-count]');
      if (c) c.textContent = n > 0 ? String(n) : '';
      b.toggleAttribute('data-has', n > 0);
    });
  }

  document.addEventListener('click', function (e) {
    var t = e.target.closest ? e.target.closest('[data-sheet-toggle],[data-sheet-close],[data-sheet-backdrop]') : null;
    if (!t) return;
    if (t.hasAttribute('data-sheet-toggle')) setOpen(!page().hasAttribute('data-sheet-open'));
    else setOpen(false);
  });
  var FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]):not([type=hidden]),select:not([disabled]),textarea:not([disabled]),summary,[tabindex]:not([tabindex="-1"])';
  document.addEventListener('keydown', function (e) {
    var p = page();
    if (!p || !p.hasAttribute('data-sheet-open')) return;
    if (e.key === 'Escape') { setOpen(false); return; }
    if (e.key !== 'Tab') return;
    // Trap Tab inside the overlay: wrap at the ends, pull stray focus back in.
    var s = sheet();
    var items = Array.prototype.filter.call(s.querySelectorAll(FOCUSABLE), function (n) { return n.offsetParent !== null; });
    if (!items.length) { e.preventDefault(); return; }
    var first = items[0], last = items[items.length - 1];
    if (!s.contains(document.activeElement)) { e.preventDefault(); first.focus(); }
    else if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  });
  document.body.addEventListener('htmx:afterSettle', function (e) {
    var s = sheet();
    if (s && (s.contains(e.target) || e.target === s)) updateCount();
  });
})();

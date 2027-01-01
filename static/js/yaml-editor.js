// yaml-editor.js: colours for the tier set editor (Settings → Tiers and a
// project's tier set).
//
// The editor is a plain <textarea> inside [data-yaml-editor] with a <pre>
// behind it. This script draws the textarea's text into the <pre> with
// colours, makes the textarea's own text transparent (.t-yaml-on), and
// grows the field to its content, numbers the lines and shows the caret
// position and the length, so the two never scroll apart. The
// textarea stays the real field: typing, undo, paste and the phone keyboard
// are the browser's own.
//
// Lines with an issue are marked. The server's check (swapped into
// #tier-check by htmx while the owner types) lists them in
// data-bad-lines="3,7".
//
// Safety: the text is the owner's, but it is never parsed as HTML. Every
// piece is a text node or a <span> whose textContent is set; nothing is
// assigned to innerHTML.
(function () {
  'use strict';

  var KEY = /^(\s*)(-\s+)?([A-Za-z0-9_-]+)(:)(?=\s|$)/;
  var DASH = /^(\s*)(-)(?=\s|$)/;

  function span(cls, text) {
    var s = document.createElement('span');
    s.className = cls;
    s.textContent = text;
    return s;
  }

  // splitComment cuts a line at a # that starts a comment: at the start or
  // after a space, and not inside quotes.
  function splitComment(line) {
    var q = '';
    for (var i = 0; i < line.length; i++) {
      var ch = line[i];
      if (q) { if (ch === q) q = ''; continue; }
      if (ch === '"' || ch === "'") { q = ch; continue; }
      if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) return [line.slice(0, i), line.slice(i)];
    }
    return [line, ''];
  }

  // value colours what follows a key or a dash: quoted strings, true/false
  // and numbers; flow-list brackets and commas are dim; the rest is plain.
  function value(out, text) {
    var re = /("(?:[^"\\]|\\.)*"?|'[^']*'?|\b(?:true|false|null)\b|\b\d+\b|[[\],{}])/g;
    var last = 0, m;
    while ((m = re.exec(text)) !== null) {
      if (m.index > last) out.appendChild(document.createTextNode(text.slice(last, m.index)));
      var t = m[0];
      var cls = t[0] === '"' || t[0] === "'" ? 't-yaml-s' : /^[[\],{}]$/.test(t) ? 't-yaml-p' : 't-yaml-b';
      out.appendChild(span(cls, t));
      last = m.index + t.length;
    }
    if (last < text.length) out.appendChild(document.createTextNode(text.slice(last)));
  }

  // line draws one line of YAML into a span.
  function line(text, bad) {
    var el = document.createElement('div');
    el.className = bad ? 't-yaml-ln t-yaml-x' : 't-yaml-ln';
    var parts = splitComment(text), code = parts[0];
    var m = KEY.exec(code);
    if (m) {
      el.appendChild(document.createTextNode(m[1]));
      if (m[2]) el.appendChild(span('t-yaml-p', m[2]));
      el.appendChild(span('t-yaml-k', m[3]));
      el.appendChild(span('t-yaml-p', m[4]));
      value(el, code.slice(m[0].length));
    } else if ((m = DASH.exec(code))) {
      el.appendChild(document.createTextNode(m[1]));
      el.appendChild(span('t-yaml-p', m[2]));
      value(el, code.slice(m[0].length));
    } else {
      value(el, code);
    }
    if (parts[1]) el.appendChild(span('t-yaml-c', parts[1]));
    return el;
  }

  function badLines() {
    var c = document.querySelector('#tier-check [data-bad-lines]');
    var set = {};
    if (c && c.dataset.badLines) {
      c.dataset.badLines.split(',').forEach(function (n) { set[n] = true; });
    }
    return set;
  }

  // gutter writes one number per line, as tall as the line is drawn (a
  // long line wraps), and marks the numbers of lines with an issue.
  function gutter(box, pre, bad) {
    var gut = box.querySelector('.t-yaml-gut');
    if (!gut) return;
    var frag = document.createDocumentFragment();
    Array.prototype.forEach.call(pre.children, function (el, i) {
      var n = document.createElement('div');
      n.textContent = String(i + 1);
      if (bad[String(i + 1)]) n.className = 't-yaml-gx';
      n.style.height = el.offsetHeight + 'px';
      frag.appendChild(n);
    });
    gut.replaceChildren(frag);
  }

  // status says where the caret is and how long the text is.
  function status(box, ta) {
    var st = box.querySelector('.t-yaml-stat');
    if (!st) return;
    var before = ta.value.slice(0, ta.selectionStart).split('\n');
    var total = ta.value.split('\n').length;
    st.textContent = 'line ' + before.length + ', col ' + (before[before.length - 1].length + 1) +
      ' · ' + total + ' lines · ' + ta.value.length + ' chars';
  }

  // draw redraws the <pre> of one editor and grows the field to its text.
  function draw(box) {
    var ta = box.querySelector('textarea'), pre = box.querySelector('pre');
    if (!ta || !pre) return;
    var bad = badLines(), lines = ta.value.split('\n');
    var frag = document.createDocumentFragment();
    lines.forEach(function (l, i) {
      frag.appendChild(line(l, bad[String(i + 1)]));
    });
    pre.replaceChildren(frag);
    box.classList.add('t-yaml-on');
    ta.style.height = 'auto';
    ta.style.height = ta.scrollHeight + 2 + 'px';
    gutter(box, pre, bad);
    status(box, ta);
  }

  function all() {
    document.querySelectorAll('[data-yaml-editor]').forEach(draw);
  }

  document.addEventListener('input', function (e) {
    var box = e.target.closest && e.target.closest('[data-yaml-editor]');
    if (box) draw(box);
  });
  // The caret moved without a change of text.
  ['keyup', 'click', 'focusin'].forEach(function (ev) {
    document.addEventListener(ev, function (e) {
      var box = e.target.closest && e.target.closest('[data-yaml-editor]');
      if (box) status(box, box.querySelector('textarea'));
    });
  });
  // The check result (new bad lines) or a whole new editor (after Save)
  // arrived: draw again.
  document.addEventListener('htmx:afterSettle', all);
  window.addEventListener('resize', all);
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', all);
  else all();
})();

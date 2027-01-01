// highlight.js — highlighter on the task page (HERO-86).
//
// Containers with data-hl-task + data-hl-target (the task description, a
// task's text attachment preview) get their saved highlights drawn over the
// rendered text, and a "Save highlight" button appears for a mouse or
// keyboard selection inside them. Clicking a highlight offers "Remove".
//
// Safety: highlight text comes from the server and is untrusted. It is only
// compared with the page text; marks are created with createElement and
// existing text nodes are moved into them. Nothing is ever assigned to
// innerHTML. Anchoring follows the W3C TextQuote idea: exact text plus a
// little prefix/suffix, so a highlight survives small edits.
(function () {
  'use strict';
  var SEL = '[data-hl-target]';
  var CTX = 32; // characters of prefix/suffix sent with a new highlight
  var pop = null;

  function containers(root) {
    var list = [];
    if (root.matches && root.matches(SEL)) list.push(root);
    if (root.querySelectorAll) list = list.concat(Array.prototype.slice.call(root.querySelectorAll(SEL)));
    return list.filter(function (c) { return c.dataset.hlTask; });
  }

  // textNodes lists the text nodes of c in order with their start offset in
  // the concatenated text (the same string Range.toString() yields).
  function textNodes(c) {
    var out = [], pos = 0, w = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
    for (var n = w.nextNode(); n; n = w.nextNode()) { out.push({ node: n, start: pos }); pos += n.data.length; }
    return { nodes: out, text: out.map(function (x) { return x.node.data; }).join('') };
  }

  // locate finds exact in text, preferring the occurrence whose prefix and
  // suffix match; -1 when the text is gone.
  function locate(text, h) {
    var best = -1, at = text.indexOf(h.exact);
    while (at !== -1) {
      var pre = !h.prefix || text.slice(0, at).endsWith(h.prefix);
      var suf = !h.suffix || text.slice(at + h.exact.length).startsWith(h.suffix);
      if (pre && suf) return at;
      if (best === -1) best = at;
      at = text.indexOf(h.exact, at + 1);
    }
    return best;
  }

  // wrap puts text [from, to) into <mark class="t-hl"> elements, one per
  // text node it spans (a passage may cross bold, links or paragraphs).
  function wrap(c, from, to, id) {
    var first = true;
    textNodes(c).nodes.forEach(function (x) {
      if (x.node.parentElement.closest('mark.t-hl')) return; // overlapping highlight: keep the first
      var s = Math.max(from, x.start), e = Math.min(to, x.start + x.node.data.length);
      if (s >= e) return null;
      var node = x.node;
      if (e - x.start < node.data.length) node.splitText(e - x.start);
      if (s > x.start) node = node.splitText(s - x.start);
      if (!node.data.trim()) return; // whitespace between blocks
      var m = document.createElement('mark');
      m.className = 't-hl';
      m.dataset.hlId = id;
      m.title = 'Highlight — click to remove';
      if (first) { // one tab stop per highlight, even when it spans nodes
        m.tabIndex = 0;
        m.setAttribute('role', 'button');
        m.setAttribute('aria-label', 'Highlight: ' + h_label(node.data) + '. Press Enter to remove');
        first = false;
      }
      node.parentNode.insertBefore(m, node);
      m.appendChild(node);
    });
  }

  function h_label(t) { return t.length > 40 ? t.slice(0, 40) + '…' : t; }

  function unwrapAll(c) {
    c.querySelectorAll('mark.t-hl').forEach(function (m) {
      while (m.firstChild) m.parentNode.insertBefore(m.firstChild, m);
      m.remove();
    });
    c.normalize();
    var o = c.nextElementSibling;
    if (o && o.classList.contains('t-hl-orphan')) o.remove();
  }

  function draw(c, list) {
    unwrapAll(c);
    var missing = 0;
    list.filter(function (h) { return h.target === c.dataset.hlTarget; }).forEach(function (h) {
      var at = locate(textNodes(c).text, h);
      if (at === -1) { missing++; return; }
      wrap(c, at, at + h.exact.length, h.id);
    });
    if (missing) {
      var p = document.createElement('p');
      p.className = 't-hl-orphan';
      p.textContent = missing + (missing === 1 ? ' highlight is' : ' highlights are') + ' no longer found in this text (it changed).';
      c.insertAdjacentElement('afterend', p); // outside: not selectable as part of the text
    }
  }

  function load(c) {
    return fetch('/tasks/' + encodeURIComponent(c.dataset.hlTask) + '/highlights', { headers: { Accept: 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : { highlights: [] }; })
      .then(function (d) { draw(c, d.highlights || []); })
      .catch(function () { /* the text stays readable without highlights */ });
  }

  // showError puts the server's message (JSON {error:{message}} from the
  // hub error handler) into msg; the status code when there is none.
  function showError(r, verb, msg, b, replace) {
    var fallback = 'Could not ' + verb + ' (' + r.status + ')';
    r.json().then(function (d) {
      return (d && d.error && d.error.message) || fallback;
    }, function () { return fallback; }).then(function (text) {
      msg.textContent = text; // textContent: the message may echo input
      b.disabled = false;
      replace();
    });
  }

  var popReturn = null; // element to refocus when the pop closes
  var touch = window.matchMedia && window.matchMedia('(pointer: coarse)').matches;

  function hidePop() {
    if (!pop) return;
    pop.remove();
    pop = null;
    if (popReturn && document.contains(popReturn)) popReturn.focus();
    popReturn = null;
  }

  // place keeps the pop on screen: above the target, below it on touch
  // (the native selection menu sits above) or when there is no room.
  function place(rect) {
    var vw = document.documentElement.clientWidth, vh = window.innerHeight, h = pop.offsetHeight, w = pop.offsetWidth;
    var top = rect.top - h - 6;
    if (touch || top < 56) top = rect.bottom + 6; // 56: sticky top bar
    if (top + h > vh - 8) top = Math.max(8, rect.top - h - 6);
    var left = Math.min(Math.max(8, rect.left), vw - w - 8);
    pop.style.top = (window.scrollY + top) + 'px';
    pop.style.left = (window.scrollX + Math.max(8, left)) + 'px';
  }

  // showPop places a small toolbar above rect with one button.
  function showPop(rect, label, onClick) {
    hidePop();
    pop = document.createElement('div');
    pop.className = 't-hl-pop';
    pop.setAttribute('role', 'dialog');
    pop.setAttribute('aria-label', label);
    var b = document.createElement('button');
    b.type = 'button';
    b.className = 't-btn';
    b.textContent = label;
    b.title = label + (touch ? '' : ' (Alt+H)');
    var msg = document.createElement('span');
    msg.className = 't-hl-msg';
    msg.setAttribute('role', 'alert');
    b.addEventListener('mousedown', function (e) { e.preventDefault(); }); // keep the selection
    b.addEventListener('click', function () { onClick(msg, b, function () { place(rect); }); });
    pop.appendChild(b);
    pop.appendChild(msg);
    document.body.appendChild(pop);
    place(rect);
    return b;
  }

  // offsetIn is the character offset of (node, offset) inside c's text.
  function offsetIn(c, node, offset) {
    var r = document.createRange();
    r.setStart(c, 0);
    r.setEnd(node, offset);
    return r.toString().length;
  }

  function onSelect() {
    var sel = window.getSelection();
    if (!sel || sel.isCollapsed || !sel.rangeCount) return null;
    var range = sel.getRangeAt(0);
    var start = range.startContainer.nodeType === 1 ? range.startContainer : range.startContainer.parentElement;
    var c = start && start.closest(SEL);
    if (!c || !c.dataset.hlTask || !c.contains(range.endContainer)) { hidePop(); return null; }
    var text = textNodes(c).text;
    var s = offsetIn(c, range.startContainer, range.startOffset), e = offsetIn(c, range.endContainer, range.endOffset);
    while (s < e && /\s/.test(text[s])) s++; // trim the selection's edges
    while (e > s && /\s/.test(text[e - 1])) e--;
    if (s >= e) return null;
    var body = { target: c.dataset.hlTarget, exact: text.slice(s, e), prefix: text.slice(Math.max(0, s - CTX), s), suffix: text.slice(e, e + CTX) };
    var btn = showPop(range.getBoundingClientRect(), 'Save highlight', function (msg, b, replace) {
      b.disabled = true;
      fetch('/tasks/' + encodeURIComponent(c.dataset.hlTask) + '/highlights', {
        method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify(body),
      }).then(function (r) {
        if (!r.ok) { showError(r, 'save', msg, b, replace); return; }
        sel.removeAllRanges();
        popReturn = null;
        hidePop();
        load(c);
      }).catch(function () { msg.textContent = 'Could not save: network error'; b.disabled = false; });
    });
    btn.setAttribute('aria-label', 'Save the selected text as a highlight');
    return btn;
  }

  function onMarkClick(m) {
    var c = m.closest(SEL);
    if (!c) return;
    popReturn = m;
    showPop(m.getBoundingClientRect(), 'Remove highlight', function (msg, b, replace) {
      b.disabled = true;
      fetch('/tasks/' + encodeURIComponent(c.dataset.hlTask) + '/highlights/' + encodeURIComponent(m.dataset.hlId), { method: 'DELETE' })
        .then(function (r) {
          if (!r.ok) { showError(r, 'remove', msg, b, replace); return; }
          hidePop();
          load(c);
        }).catch(function () { msg.textContent = 'Could not remove: network error'; b.disabled = false; });
    }).focus();
  }

  document.addEventListener('mouseup', function (e) {
    if (pop && pop.contains(e.target)) return;
    var m = e.target.closest && e.target.closest('mark.t-hl');
    if (m && !e.target.closest('a') && window.getSelection().isCollapsed) { onMarkClick(m); return; }
    setTimeout(function () { if (window.getSelection().isCollapsed) hidePop(); else onSelect(); }, 0);
  });
  // Touch: a long-press selection fires selectionchange, not mouseup.
  var selTimer = null;
  document.addEventListener('selectionchange', function () {
    if (!touch) return;
    clearTimeout(selTimer);
    selTimer = setTimeout(function () {
      if (pop && pop.contains(document.activeElement)) return;
      if (!window.getSelection().isCollapsed) onSelect();
    }, 250);
  });
  document.addEventListener('keyup', function (e) {
    if (e.key === 'Escape') { hidePop(); return; }
    if (e.shiftKey && /^Arrow|^Home$|^End$/.test(e.key)) {
      var b = onSelect();
      if (b) popReturn = document.activeElement;
      return;
    }
    var m = document.activeElement;
    if ((e.key === 'Enter' || e.key === ' ') && m && m.matches && m.matches('mark.t-hl')) { e.preventDefault(); onMarkClick(m); }
  });
  // Keyboard: after selecting with Shift+arrows, Alt+H moves focus to the
  // toolbar (focusing it on every keyup would stop the selection growing).
  document.addEventListener('keydown', function (e) {
    if (e.altKey && (e.key === 'h' || e.key === 'H') && pop) { e.preventDefault(); pop.querySelector('button').focus(); }
  });

  // scan draws containers under root that are not drawn yet. A container
  // that an htmx swap replaced is a new element, so it is drawn again; live
  // refreshes elsewhere on the page do not touch the text or a selection.
  function scan(root) {
    containers(root).forEach(function (c) {
      if (c.dataset.hlDrawn) return;
      c.dataset.hlDrawn = '1';
      load(c);
    });
  }
  document.addEventListener('DOMContentLoaded', function () { scan(document); });
  document.addEventListener('htmx:afterSettle', function (e) { scan(e.detail.elt || document); });
  document.addEventListener('htmx:beforeSwap', function (e) {
    var t = e.detail.target;
    if (pop && t && t.querySelector && t.querySelector(SEL)) hidePop(); // the text under the pop is being replaced
  });
})();

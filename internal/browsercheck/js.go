package browsercheck

// layoutJS measures the page in the browser. %d is the minimum touch target
// in CSS pixels (44 on a phone, 24 on a desktop: WCAG 2.5.5 / 2.5.8).
//
// A control's hit area is its box plus an absolutely placed ::after with a
// negative inset, the usual way to grow a small chip's target without
// growing the chip. Inline links inside running text are exempt (WCAG 2.5.8
// "inline" exception), as are hidden and disabled controls.
const layoutJS = `(() => {
  const min = %d;
  const d = document.documentElement;
  const sel = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[role=tab],[role=checkbox]';
  const px = v => { const n = parseFloat(v); return isNaN(n) ? 0 : n; };
  const name = el => {
    let s = el.tagName.toLowerCase();
    if (el.id) s += '#' + el.id;
    else if (el.classList.length) s += '.' + [...el.classList].slice(0, 2).join('.');
    const t = (el.getAttribute('aria-label') || el.textContent || el.value || '').trim().replace(/\s+/g, ' ');
    return t ? s + ' "' + t.slice(0, 30) + '"' : s;
  };
  const small = [];
  for (const el of document.querySelectorAll(sel)) {
    if (small.length >= 10) break;
    if (el.disabled || el.closest('[hidden],[aria-hidden=true]')) continue;
    const cs = getComputedStyle(el);
    if (cs.visibility === 'hidden' || cs.display === 'none') continue;
    if (cs.display === 'inline' && el.tagName === 'A') continue;
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    // Visually hidden (sr-only, 1x1): a screen-reader control that is
    // operated through its label, not a tap target of its own.
    if (r.width <= 1 && r.height <= 1) continue;
    // Parked off-screen until focused (skip links): not a tap target.
    if (r.right <= 0 || r.left >= d.clientWidth) continue;
    let w = r.width, h = r.height;
    const af = getComputedStyle(el, '::after');
    if (af.content !== 'none' && af.position === 'absolute') {
      w += Math.max(0, -px(af.left)) + Math.max(0, -px(af.right));
      h += Math.max(0, -px(af.top)) + Math.max(0, -px(af.bottom));
    }
    if (w < min - 0.5 || h < min - 0.5) small.push(name(el) + ' ' + Math.round(w) + 'x' + Math.round(h));
  }
  return {scrollWidth: d.scrollWidth, clientWidth: d.clientWidth, small};
})()`

// axeRunJS runs after axe.min.js is evaluated: WCAG 2.x A and AA rules,
// serious and critical violations only (minor ones would bury the rest),
// at most 5 nodes each.
const axeRunJS = `axe.run(document, {runOnly: {type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']}, resultTypes: ['violations']})
  .then(r => r.violations
    .filter(v => v.impact === 'serious' || v.impact === 'critical')
    .map(v => ({id: v.id, help: v.help, impact: v.impact, nodes: v.nodes.slice(0, 5).map(n => n.target.join(' '))})))`

// Theme: applied before first paint (no flash), loaded synchronously from
// <head> as an external file because the strict CSP forbids inline scripts.
// The choice lives on the user profile; the "theme" cookie mirrors it (see
// auth/handlers/api/theme.go). system = follow the device, also when it
// switches at runtime.
(function() {
	function saved() {
		var m = document.cookie.match(/(?:^|; )theme=(system|light|dark)/);
		if (m) return m[1];
		try { return localStorage.getItem('theme') || 'system'; } catch (e) { return 'system'; }
	}
	var mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
	function apply(t) {
		var dark = t === 'dark' || (t === 'system' && (!mq || mq.matches));
		document.documentElement.classList.toggle('dark', dark);
		document.documentElement.dataset.themeChoice = t;
		var b = document.querySelectorAll('[data-theme-label]');
		for (var i = 0; i < b.length; i++) b[i].textContent = 'THEME: ' + (t === 'system' ? 'AUTO' : t.toUpperCase());
	}
	apply(saved());
	if (mq && mq.addEventListener) mq.addEventListener('change', function() { if (saved() === 'system') apply('system'); });
	document.addEventListener('DOMContentLoaded', function() { apply(saved()); });
	// Boosted page changes swap the body: label the new THEME button too.
	document.addEventListener('htmx:afterSettle', function() { apply(saved()); });
	// Set a theme: cookie now (next paint), profile in the background.
	window.setTheme = function(t) {
		if (t !== 'system' && t !== 'light' && t !== 'dark') return;
		document.cookie = 'theme=' + t + '; path=/; max-age=31536000; samesite=lax';
		try { localStorage.removeItem('theme'); } catch (e) {}
		apply(t);
		fetch('/settings/theme', { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: 'theme=' + t }).catch(function () {}); // the cookie already applies; the profile copy retries on the next change
	};
	// THEME button: cycle auto → light → dark → auto.
	window.toggleTheme = function() {
		window.setTheme({ system: 'light', light: 'dark', dark: 'system' }[saved()] || 'system');
	};
})();

// Delegated handlers replace the inline onclick/onchange attributes of the
// THEME buttons and the profile select (data-* instead of code in markup).
document.addEventListener('click', function (e) {
  if (e.target.closest && e.target.closest('[data-theme-toggle]')) window.toggleTheme();
});
document.addEventListener('change', function (e) {
  var sel = e.target;
  if (!sel.matches || !sel.matches('[data-theme-select]')) return;
  window.setTheme(sel.value);
  var st = document.getElementById('theme-status');
  if (st) st.textContent = 'theme saved: ' + sel.value;
});

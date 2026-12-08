package web

// listTrigger makes a list page live (HERO-38). The panel re-fetches its own
// URL (hx-get="" means the current location in htmx) and swaps only the
// panel, on:
//   - gtd-changed: a local action or the server's push (any task or thought
//     of the tenant changed), unless the reader is typing in a field of the
//     panel (the search box), which a swap would wipe;
//   - fresh-refresh: a click on the freshness dot;
//   - a slow poll while the push stream is down (window.iamStreamOff).
func listTrigger() string {
	return "gtd-changed[!document.activeElement.closest('#view-panel input, #view-panel textarea, #view-panel select')] from:body, fresh-refresh, every 5m [window.iamStreamOff]"
}

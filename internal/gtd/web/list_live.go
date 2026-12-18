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
	return "gtd-changed from:body, fresh-refresh, poll-offline-5m from:body"
}

// listSkip is the data-skip-while value of that panel: no push while the
// reader types in one of its fields.
const listSkip = "gtd-changed|any|#view-panel input:focus, #view-panel textarea:focus, #view-panel select:focus"

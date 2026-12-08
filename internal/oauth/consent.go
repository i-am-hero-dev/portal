package oauth

// ConsentData feeds the consent page.
type ConsentData struct {
	Client   string // registered client name, e.g. "Claude Code"
	Redirect string // origin the browser returns to, e.g. http://localhost:53120
	// Local: the redirect is a loopback address (a CLI/desktop app on this
	// machine). Otherwise the page warns, since client names are self-chosen.
	Local bool
	Req   authRequest
	// Areas are the user's project areas; the user may limit the client to one.
	Areas []string
	Error string
}

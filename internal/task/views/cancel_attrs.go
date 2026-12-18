package views

import "github.com/a-h/templ"

// hxSwapAttr is the htmx swap attribute name (goconst: repeated in several views).
const hxSwapAttr = "hx-swap"

// cancelAttrs is the htmx wiring of an inline editor's Cancel button
// (HERO-242): GET the view fragment from url and swap it over the editor
// (#target). data-cancel makes static/js/app.js keep the field focused on
// mousedown, so a blur-saving editor does not save when Cancel is pressed.
func cancelAttrs(url, target string) templ.Attributes {
	return templ.Attributes{"data-cancel": true, "hx-get": url, "hx-target": target, hxSwapAttr: "outerHTML"}
}

package components

import "github.com/a-h/templ"

// ButtonKind is one of the button kinds of docs/mockups/buttons.html (HERO-240).
// Each kind has exactly one hover, defined in terminal.css ("Buttons" block).
type ButtonKind string

const (
	// KindDefault is the outline button for most actions; hover = orange edge.
	KindDefault ButtonKind = ""
	// KindPrimary is the ink-inverted main action, one per panel.
	KindPrimary ButtonKind = "pri"
	// KindOK is the positive verdict (accept): outline, green fill on hover.
	KindOK ButtonKind = "ok"
	// KindDanger is the negative verdict or a delete: outline, red fill on hover.
	KindDanger ButtonKind = "bad"
	// KindFill is the orange capture / composer send button.
	KindFill ButtonKind = "fill"
)

// ButtonSize is the height step: sm 24, md 30 (default), lg 36. On phones every
// size is 44px, set once in CSS, so callers never add per-panel overrides.
type ButtonSize string

const (
	SizeMD ButtonSize = ""
	SizeSM ButtonSize = "sm"
	SizeLG ButtonSize = "lg"
)

// ButtonProps configures Button. The label is the component's children, so it
// goes through templ escaping like any other text.
type ButtonProps struct {
	Kind ButtonKind
	Size ButtonSize
	// Type is the HTML button type; empty means "button", so a button never
	// submits a form by accident. Pass "submit" for a form's send button.
	Type string
	// Class adds layout classes (margins, flex) — never colour or size, those
	// come from Kind and Size.
	Class string
	// Attrs carries id, name, value, hx-*, aria-*, data-*. Values are escaped by templ.
	Attrs templ.Attributes
}

// buttonClass builds the class list from the kind and size, so the CSS names
// live in one place.
func buttonClass(p ButtonProps) string {
	c := "t-btn"
	if p.Kind != KindDefault {
		c += " t-btn-" + string(p.Kind)
	}
	if p.Size != SizeMD {
		c += " t-btn-" + string(p.Size)
	}
	if p.Class != "" {
		c += " " + p.Class
	}
	return c
}

// buttonType defaults to "button" (see ButtonProps.Type).
func buttonType(p ButtonProps) string {
	if p.Type == "" {
		return "button"
	}
	return p.Type
}

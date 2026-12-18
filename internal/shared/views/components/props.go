// Package components provides shared Templ UI components used across public
// and authenticated pages. Components are pure presentation — props in, HTML out.
// They consume design tokens defined in internal/apps/assets/css/app.css.
package components

// LayoutProps configures the base HTML shell rendered by the Layout component.
// Every page uses Layout to get consistent <head>, fonts, scripts, and body styling.
type LayoutProps struct {
	// Title is the page title shown in the browser tab (appended with " - iamhero.dev").
	Title string

	// Description is an optional meta description for SEO / social sharing.
	Description string

	// OGImage is an optional Open Graph image URL for social sharing previews.
	OGImage string

	// BodyClass allows pages to append extra CSS classes to <body> (e.g. "flex items-center").
	BodyClass string

	// IsAuthenticated marks pages rendered for a signed-in user.
	IsAuthenticated bool
}

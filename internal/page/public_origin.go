package page

// WithPublicOrigin sets the site public pages are addressed on when it is not
// the task pages site (PUBLIC_PAGES_BASE_URL). Empty keeps them together.
func (h *Handler) WithPublicOrigin(origin string) *Handler {
	h.publicOrigin = origin
	return h
}

// originOf is the site a page is addressed on: the public site for a public
// page when there is one, else the task pages site.
func (h *Handler) originOf(p *Page) string {
	if p.Kind == KindPublic && h.publicOrigin != "" {
		return h.publicOrigin
	}
	return h.pagesOrigin
}

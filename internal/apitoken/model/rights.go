package model

// Rights are what a key lets a session be given.
type Rights struct {
	Role           string // what people call it, "" without one
	Works, Reviews bool
}

// Rights of the key, by its scopes.
func (t *Token) Rights() Rights {
	return Rights{Role: RoleName(t.Role), Works: t.HasScope(ScopeTasksWork), Reviews: t.HasScope(ScopeReviewsWrite)}
}

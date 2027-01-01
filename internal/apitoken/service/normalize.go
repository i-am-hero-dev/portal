package service

import (
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
)

// normalizeScopes validates and de-duplicates scopes.
func normalizeScopes(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, sc := range in {
		sc = strings.TrimSpace(sc)
		if !model.IsValidScope(sc) {
			return nil, apitoken.ErrInvalidScope
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		return nil, apitoken.ErrScopeRequired
	}
	if seen[model.ScopeReleasesWrite] && !seen[model.ScopeTasksWrite] {
		return nil, apitoken.ErrReleasesNeedWrite
	}
	return out, nil
}

// scopesOf returns the scopes of a new key: those of its role, or the chosen ones.
func scopesOf(in *apitoken.CreateInput) ([]string, error) {
	if in.Role == "" {
		return normalizeScopes(in.Scopes)
	}
	scopes := model.RoleScopes(in.Role)
	switch {
	case len(scopes) == 0:
		return nil, apitoken.ErrInvalidRole
	case len(in.Scopes) > 0:
		return nil, apitoken.ErrRoleAndScopes
	case in.Role == model.KeyProjectManager && len(in.Areas) > 0:
		return nil, apitoken.ErrManagerNeedsAll
	}
	return scopes, nil
}

// normalizeAreas trims and de-duplicates area names. Nil stays nil, which
// means "all areas".
func normalizeAreas(in []string) ([]string, error) {
	if len(in) > 20 {
		return nil, apitoken.ErrInvalidArea
	}
	var out []string
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a == "" || utf8.RuneCountInString(a) > 60 {
			return nil, apitoken.ErrInvalidArea
		}
		if !areascope.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// dedupAreas drops names that became the same area after canonical
// spelling was applied ("work" and "Work" both resolving to "Work").
func dedupAreas(in []string) []string {
	var out []string
	for _, a := range in {
		if !areascope.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

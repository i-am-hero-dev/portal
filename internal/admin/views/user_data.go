package views

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/admin/model"
)

// UserPageData feeds the page of one account.
type UserPageData struct {
	User *model.UserDetail
}

// userStats are the cells of the numbers row on the user page.
func userStats(u *model.UserDetail) []stat {
	return []stat{
		{"tasks", fmt.Sprint(u.Tasks), "not deleted"},
		{"projects", fmt.Sprint(u.Projects), "not deleted"},
		{"runners", fmt.Sprint(u.Runners), "not revoked"},
		{"API tokens", fmt.Sprint(u.Tokens), "still valid"},
		{"signed up", dayText(u.CreatedAt), "seen " + seenText(u.LastSeenAt)},
	}
}

// kv is one label and its value in a key-value panel.
type kv struct{ Label, Value string }

// signupRows lists the non-empty details of the sign-up record in a fixed
// order, after the name and sign-in methods of the account. Every value came
// from the visitor's browser, so the template prints them as escaped text.
func signupRows(u *model.UserDetail) []kv {
	all := []kv{{"Name", u.DisplayName}, {"Signed in with", strings.Join(u.Providers, ", ")}}
	if s := u.Signup; s != nil {
		all = append(all,
			kv{"Method", s.Provider}, kv{"IP", s.IP}, kv{"Country", s.Country}, kv{"Browser", s.UserAgent},
			kv{"Came from", s.Referrer}, kv{"First page", s.Landing},
			kv{"utm_source", s.UTMSource}, kv{"utm_medium", s.UTMMedium}, kv{"utm_campaign", s.UTMCampaign},
		)
	}
	out := all[:0]
	for _, r := range all {
		if r.Value != "" {
			out = append(out, r)
		}
	}
	return out
}

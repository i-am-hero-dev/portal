package signupnotice


// row is one line of the notice table: a label and the visitor's value.
type row struct{ Label, Value string }

// rows lists the non-empty details in a fixed order. Values are shown as text
// (templ escapes them): every one of them came from the visitor's browser.
func rows(in *Input) []row {
	s := in.Signup
	all := []row{
		{"Email", in.Email}, {"Name", in.DisplayName}, {"Signed in with", s.Provider},
		{"When (UTC)", in.CreatedAt.UTC().Format("2006-01-02 15:04")},
		{"IP", s.IP}, {"Country", s.Country}, {"Browser", s.UserAgent},
		{"Came from", s.Referrer}, {"First page", s.Landing},
		{"utm_source", s.UTMSource}, {"utm_medium", s.UTMMedium}, {"utm_campaign", s.UTMCampaign},
	}
	out := all[:0]
	for _, r := range all {
		if r.Value != "" {
			out = append(out, r)
		}
	}
	return out
}

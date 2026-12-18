package model

// Signup is where a new user came from, recorded once when the account is
// created. It feeds the owner's "new user" notice and the admin page. Every
// field comes from the visitor's browser (headers, the first-visit cookie)
// and is therefore untrusted text: it is shown escaped and never used in a
// URL or a query.
type Signup struct {
	// Provider is how the account was made: "github", "google", "email"...
	Provider string `bson:"provider" json:"provider"`
	// IP is the client address the hub saw (Cloudflare/nginx real-IP header).
	IP string `bson:"ip,omitempty" json:"ip,omitempty"`
	// Country is Cloudflare's two-letter guess from the IP (CF-IPCountry).
	Country string `bson:"country,omitempty" json:"country,omitempty"`
	// UserAgent is the browser's User-Agent, cut to a sane length.
	UserAgent string `bson:"userAgent,omitempty" json:"userAgent,omitempty"`
	// Referrer is the page that linked to the first visit (another site).
	Referrer string `bson:"referrer,omitempty" json:"referrer,omitempty"`
	// Landing is the first path visited on iamhero.
	Landing string `bson:"landing,omitempty" json:"landing,omitempty"`
	// UTM are the utm_source / utm_medium / utm_campaign of the first visit.
	UTMSource   string `bson:"utmSource,omitempty" json:"utmSource,omitempty"`
	UTMMedium   string `bson:"utmMedium,omitempty" json:"utmMedium,omitempty"`
	UTMCampaign string `bson:"utmCampaign,omitempty" json:"utmCampaign,omitempty"`
}

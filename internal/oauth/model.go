// Package oauth is a small OAuth 2.1 authorization server for the MCP
// endpoint, as the MCP authorization spec expects: discovery metadata,
// dynamic client registration, the authorization-code flow with PKCE
// (S256 only, public clients) and a token endpoint.
//
// The access token it issues is an ordinary agent API token (apitoken):
// the existing bearer middleware authenticates it, it shows up in
// Settings → API tokens and is revoked there. So there is no second token
// system to review — this package only decides who gets a token.
package oauth

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Client is a dynamically registered OAuth client (Claude Code, Claude
// Desktop, …). Public client: no secret, PKCE protects the code.
type Client struct {
	ID           bson.ObjectID `bson:"_id,omitempty"`
	ClientID     string        `bson:"clientID"`
	Name         string        `bson:"name"`
	RedirectURIs []string      `bson:"redirectURIs"`
	CreatedAt    time.Time     `bson:"createdAt"`
	// ExpiresAt is set at registration and cleared when the client first gets
	// a code issued (a user approved it). A TTL index deletes clients that
	// never reached that point, so POST /oauth/register cannot fill the
	// collection forever (HERO-265). Clients registered before this field
	// existed have none and never expire.
	ExpiresAt *time.Time `bson:"expiresAt,omitempty"`
}

// Code is a one-time authorization code waiting to be exchanged. Only the
// hash of the code is stored. ExpiresAt also drives a TTL index.
type Code struct {
	ID            bson.ObjectID `bson:"_id,omitempty"`
	Hash          string        `bson:"hash"`
	ClientID      string        `bson:"clientID"`
	RedirectURI   string        `bson:"redirectURI"`
	TenantID      string        `bson:"tenantID"`
	UserID        string        `bson:"userID,omitempty"` // the person who approved; the token is theirs
	CodeChallenge string        `bson:"codeChallenge"`    // base64url(SHA-256(verifier))
	// Areas the user limited the client to on the consent page; the access
	// token inherits them. Empty = all areas.
	Areas     []string  `bson:"areas,omitempty"`
	ExpiresAt time.Time `bson:"expiresAt"`
}

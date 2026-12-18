// Package model provides auth domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Preferences holds user notification and display preferences.
type Preferences struct {
	EmailNotifications bool   `bson:"emailNotifications" json:"emailNotifications"`
	DigestFrequency    string `bson:"digestFrequency" json:"digestFrequency"` // "daily", "weekly", "none"
	// Theme is the UI theme: "light", "dark", or "" / "system" to follow the
	// device. Kept on the profile so a new device starts with the user's choice.
	Theme string `bson:"theme,omitempty" json:"theme,omitempty"`
	// FocusArea limits the GTD views to one area of responsibility ("" =
	// all areas). Like the theme it is mirrored into a cookie.
	FocusArea string `bson:"focusArea,omitempty" json:"focusArea,omitempty"`
}

// User represents an authenticated user.
type User struct {
	ID          bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID    string        `bson:"tenantID" json:"tenantID"`
	Email       string        `bson:"email" json:"email"`
	DisplayName string        `bson:"displayName" json:"displayName"`
	AvatarURL   string        `bson:"avatarURL" json:"avatarURL"`
	Bio         string        `bson:"bio" json:"bio"`
	Tier        string        `bson:"tier" json:"tier"`
	// RateTier is the request-rate level for API tokens and MCP: "simple"
	// (also when empty, so every new user starts there) or "advanced". Only
	// the owner changes it, on the admin page; see billing/model.RateTier.
	RateTier      string         `bson:"rateTier,omitempty" json:"-"`
	Preferences   Preferences    `bson:"preferences" json:"preferences"`
	AuthProviders []AuthProvider `bson:"authProviders" json:"authProviders"`
	// LastSeenAt records when the user was last active. Updated by debounced
	// middleware (Redis TTL) to avoid excessive MongoDB writes. Nil for users
	// who have never been tracked — callers should fallback to CreatedAt.
	LastSeenAt *time.Time `bson:"lastSeenAt,omitempty" json:"lastSeenAt,omitempty"`
	// Signup is where the user came from when the account was made; nil
	// for accounts created before it was recorded.
	Signup    *Signup    `bson:"signup,omitempty" json:"-"`
	CreatedAt time.Time  `bson:"createdAt" json:"createdAt"`
	UpdatedAt time.Time  `bson:"updatedAt" json:"updatedAt"`
	DeletedAt *time.Time `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
}

// ProfileUpdate holds optional fields for partial profile updates.
// Pointer fields allow distinguishing between "not provided" and "set to zero value".
type ProfileUpdate struct {
	DisplayName *string      `json:"displayName,omitempty"`
	Bio         *string      `json:"bio,omitempty"`
	AvatarURL   *string      `json:"avatarURL,omitempty"`
	Preferences *Preferences `json:"preferences,omitempty"`
	// Theme sets only preferences.theme, leaving the other preferences alone.
	Theme *string `json:"theme,omitempty"`
	// FocusArea sets only preferences.focusArea ("" = all areas).
	FocusArea *string `json:"focusArea,omitempty"`
}

// AuthProvider represents a linked authentication provider. The sealed token
// fields are never serialised to JSON: /auth/profile returns *User and must
// not hand out ciphertexts or key ids (HERO-354).
type AuthProvider struct {
	Type         string    `bson:"type" json:"type"`
	ExternalID   string    `bson:"externalID" json:"externalID"`
	AccessToken  string    `bson:"accessToken" json:"-"`
	RefreshToken string    `bson:"refreshToken" json:"-"`
	TokenExpiry  string    `bson:"tokenExpiry" json:"tokenExpiry"`
	LinkedAt     time.Time `bson:"linkedAt" json:"linkedAt"`
}

// IDHex returns the hex string representation of the user ID.
func (u *User) IDHex() string {
	return u.ID.Hex()
}

// Theme values. ThemeSystem follows the device's light/dark setting.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// IsValidTheme reports whether t is a known theme value.
func IsValidTheme(t string) bool {
	return t == ThemeSystem || t == ThemeLight || t == ThemeDark
}

// WithoutProviderTokens returns a copy of u whose linked providers carry no
// access/refresh tokens, for audit snapshots and any other place that must
// not keep sealed OAuth tokens (HERO-354). u is not modified.
func (u *User) WithoutProviderTokens() *User {
	if u == nil {
		return nil
	}
	c := *u
	c.AuthProviders = make([]AuthProvider, len(u.AuthProviders))
	for i, p := range u.AuthProviders {
		p.AccessToken, p.RefreshToken = "", ""
		c.AuthProviders[i] = p
	}
	return &c
}

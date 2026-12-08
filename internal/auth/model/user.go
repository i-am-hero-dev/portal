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
	ID            bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	TenantID      string         `bson:"tenantID" json:"tenantID"`
	Email         string         `bson:"email" json:"email"`
	DisplayName   string         `bson:"displayName" json:"displayName"`
	AvatarURL     string         `bson:"avatarURL" json:"avatarURL"`
	Bio           string         `bson:"bio" json:"bio"`
	Tier          string         `bson:"tier" json:"tier"`
	Preferences   Preferences    `bson:"preferences" json:"preferences"`
	AuthProviders []AuthProvider `bson:"authProviders" json:"authProviders"`
	// LastSeenAt records when the user was last active. Updated by debounced
	// middleware (Redis TTL) to avoid excessive MongoDB writes. Nil for users
	// who have never been tracked — callers should fallback to CreatedAt.
	LastSeenAt *time.Time `bson:"lastSeenAt,omitempty" json:"lastSeenAt,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt" json:"createdAt"`
	UpdatedAt  time.Time  `bson:"updatedAt" json:"updatedAt"`
	DeletedAt  *time.Time `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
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

// AuthProvider represents a linked authentication provider.
type AuthProvider struct {
	Type         string    `bson:"type" json:"type"`
	ExternalID   string    `bson:"externalID" json:"externalID"`
	AccessToken  string    `bson:"accessToken" json:"accessToken"`
	RefreshToken string    `bson:"refreshToken" json:"refreshToken"`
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

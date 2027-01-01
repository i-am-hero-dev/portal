package model

import (
	"strings"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/vaultlink"
)

// ErrOthersVaultLink: the same vault: text is already on the task and names a
// file in the vault of the member who added it.
var ErrOthersVaultLink = errx.Conflict("another member added this vault link; it opens a file in their vault")

// A vault: reference names a vault by name only, and vaults belong to one
// person, so the same text can mean different files for two members of a
// shared tenant. The person who put it on the task says whose vault it is.
// An empty person is a reference stored before shared tenants, when the
// tenant was the person.

// VaultRefOf reports whether raw, put on the task by addedBy, names a file in
// person's own vault.
func (t *Task) VaultRefOf(raw, addedBy, person string) bool {
	if addedBy == "" {
		addedBy = t.TenantID
	}
	return person != "" && addedBy == person && vaultlink.IsRef(raw)
}

// OtherVault reports whether raw is a file in the vault of somebody other
// than person: they see the link on the task but cannot open it.
func (t *Task) OtherVault(raw, addedBy, person string) bool {
	return vaultlink.IsRef(raw) && !t.VaultRefOf(raw, addedBy, person)
}

// HasOthersVaultLink reports whether url is already a link of the task to a
// file in the vault of somebody other than person.
func (t *Task) HasOthersVaultLink(url, person string) bool {
	url = strings.TrimSpace(url)
	for _, l := range t.Links {
		if l.URL == url && t.OtherVault(l.URL, l.ByPerson, person) {
			return true
		}
	}
	return false
}

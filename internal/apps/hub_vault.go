// Package apps — hub_vault.go adapts vaults for the Profile page (HERO-117).
package apps

import (
	"context"
	"fmt"
	"net/url"

	"iamhero.dev/internal/auth/views"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

// vaultAdmin is what the Profile panel does with the vaults of the person in ctx.
type vaultAdmin interface {
	Create(ctx context.Context, name string) (*vault.Vault, string, error)
	NewEnrollCode(ctx context.Context, name string) (string, error)
	SetDisabled(ctx context.Context, name string, disabled bool) error
	List(ctx context.Context) ([]*vault.Vault, error)
}

// profileVaults adapts the vault service for the Profile panel.
type profileVaults struct {
	svc vaultAdmin
	hub string // public hub URL for the enrol command
}

func (p profileVaults) HubURL() string { return p.hub }

// admin: managing sources needs a session that is not limited to areas,
// same rule as MCP vault_create.
func admin(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errx.Forbidden("file sources are managed only from a session that is not limited to areas")
	}
	return nil
}

func (p profileVaults) Create(ctx context.Context, name string) (string, error) {
	if err := admin(ctx); err != nil {
		return "", err
	}
	_, code, err := p.svc.Create(ctx, name)
	return code, err
}

func (p profileVaults) NewCode(ctx context.Context, name string) (string, error) {
	if err := admin(ctx); err != nil {
		return "", err
	}
	return p.svc.NewEnrollCode(ctx, name)
}

func (p profileVaults) SetDisabled(ctx context.Context, name string, disabled bool) error {
	if err := admin(ctx); err != nil {
		return err
	}
	return p.svc.SetDisabled(ctx, name, disabled)
}

func (p profileVaults) VaultRows(ctx context.Context) ([]views.VaultRow, error) {
	list, err := p.svc.List(ctx)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	rows := make([]views.VaultRow, 0, len(list))
	for _, v := range list {
		r := views.VaultRow{Name: v.Name, State: "never"}
		if u, err := url.Parse(v.BaseURL); err == nil {
			r.Host = u.Host
		}
		if v.Beat != nil {
			r.State = "offline"
			if v.Online(now) {
				r.State, r.OfflineIn = "online", v.Beat.At.Add(vault.OnlineWindow).Sub(now)
			}
			r.Outdated = vaultlink.Outdated(v.Beat.Version)
			r.Detail = fmt.Sprintf("%d files · %s · seen %s UTC", v.Beat.Files, v.Beat.Version, v.Beat.At.UTC().Format("2006-01-02 15:04"))
		}
		if v.Disabled {
			r.State, r.OfflineIn = "disabled", 0
		}
		rows = append(rows, r)
	}
	return rows, nil
}

package vault

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"time"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

// Link is a minted, short-lived URL to one vault file.
type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	Vault     string    `json:"vault"`
	Path      string    `json:"path"`
}

// ParseRef splits "vault:<name>/<path>" and checks both parts.
func ParseRef(ref string) (name, path string, err error) {
	name, path, err = vaultlink.ParseRef(ref)
	if err != nil {
		return "", "", errx.Validation("vault link must look like vault:<vault>/<path> (no leading /, no .., no .env or sync folders), e.g. vault:notes/projects/x.md")
	}
	return name, path, nil
}

// Mint signs a link to ref for taskKey. The caller has already checked that
// the requester may see the task and that ref names their own vault (CheckLink);
// only the vaults of the person behind the request are looked at, so another
// member's vault is simply not found.
func (s *Service) Mint(ctx context.Context, ref, taskKey, userID string) (*Link, error) {
	if s.keys == nil {
		return nil, errx.NotFound("vault links are not configured on this server")
	}
	// Area limits apply to tasks, not to files: a vault has no areas, so a
	// token or session limited to some areas could otherwise link and open
	// any file of the vault. Owner decision (HERO-127): no vault access for
	// limited callers at all.
	if areascope.From(ctx) != nil {
		return nil, errx.Forbidden("vault files are not available to a token or session limited to areas")
	}
	name, path, err := ParseRef(ref)
	if err != nil {
		return nil, err
	}
	ctx = ownVaults(ctx)
	v, err := s.store.ByName(ctx, name)
	if err != nil {
		return nil, errx.NotFound(fmt.Sprintf("vault %q not found", name))
	}
	now := utc.Now()
	switch {
	case v.Disabled:
		return nil, errx.Conflict(fmt.Sprintf("vault %s is disabled", v.Name))
	case v.Beat == nil || v.BaseURL == "":
		return nil, errx.Conflict(fmt.Sprintf("vault %s has never come online; install and enroll files-proxy", v.Name))
	case !v.Online(now):
		return nil, errx.Conflict(fmt.Sprintf("vault %s is offline, last seen %d min ago", v.Name, int(now.Sub(v.Beat.At).Minutes())))
	}
	kid, key := s.keys.Active()
	exp := now.Add(vaultlink.TTL)
	c := vaultlink.Claims{Aud: v.ID.Hex(), Kid: kid, Path: path, Exp: exp.Unix(), JTI: rand.Text(), Task: taskKey, User: userID}
	tok, err := vaultlink.Sign(c, key)
	if err != nil {
		return nil, err
	}
	s.audit.Insert(ctx, &auditmodel.Audit{
		ObjectResource: "vault_file", ObjectAction: "mint", ObjectID: v.ID.Hex(), UserID: userID,
		To: map[string]string{"task": taskKey, "path": path, "jti": c.JTI},
	})
	return &Link{URL: v.BaseURL + "/f/" + url.PathEscape(tok), ExpiresAt: exp, Vault: v.Name, Path: path}, nil
}

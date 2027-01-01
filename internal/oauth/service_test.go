package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// memStore is an in-memory Storage.
type memStore struct {
	clients map[string]*Client
	codes   map[string]*Code
}

func newMem() *memStore { return &memStore{clients: map[string]*Client{}, codes: map[string]*Code{}} }

func (m *memStore) CreateClient(_ context.Context, c *Client) error {
	m.clients[c.ClientID] = c
	return nil
}

func (m *memStore) FindClient(_ context.Context, id string) (*Client, error) {
	if c, ok := m.clients[id]; ok {
		return c, nil
	}
	return nil, ErrNotFound
}

func (m *memStore) CreateCode(_ context.Context, c *Code) error {
	m.codes[c.Hash] = c
	return nil
}

func (m *memStore) TakeCode(_ context.Context, h string) (*Code, error) {
	c, ok := m.codes[h]
	if !ok || !c.ExpiresAt.After(utc.Now()) {
		return nil, ErrNotFound
	}
	delete(m.codes, h)
	return c, nil
}

func (m *memStore) CountPending(context.Context) (int64, error) {
	var n int64
	for _, c := range m.clients {
		if c.ExpiresAt != nil {
			n++
		}
	}
	return n, nil
}

func (m *memStore) MarkClientUsed(_ context.Context, id string) error {
	if c, ok := m.clients[id]; ok {
		c.ExpiresAt = nil
	}
	return nil
}

func (m *memStore) EnsureIndexes(context.Context) error { return nil }

// fakeMinter records what token was minted for whom.
type fakeMinter struct {
	tenant, owner, actorType, name string
}

func (f *fakeMinter) CreateOAuth(ctx context.Context, in *apitoken.CreateInput, _ string) (*apitoken.OAuthGrant, error) {
	f.tenant, f.owner, f.actorType, f.name = tenant.MustGet(ctx), actor.Owner(ctx), in.ActorType, in.Name
	return &apitoken.OAuthGrant{Access: "ihr_test", Refresh: "ihrr_test"}, nil
}

func (f *fakeMinter) Refresh(context.Context, string, string) (*apitoken.OAuthGrant, error) {
	return nil, apitoken.ErrInvalidRefresh
}

func challengeFor(v string) string {
	s := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(s[:])
}

func TestFlow_RegisterAuthorizeExchange(t *testing.T) {
	minter := &fakeMinter{}
	svc := NewService(newMem(), minter, zap.NewNop())
	ctx := context.Background()
	redirect := "http://localhost:53120/callback"

	cl, err := svc.Register(ctx, "Claude Code", []string{redirect})
	require.NoError(t, err)
	_, err = svc.Client(ctx, cl.ClientID, "http://localhost:9999/other")
	require.ErrorIs(t, err, ErrInvalidRedirect, "redirect must match exactly")

	verifier := strings.Repeat("v", 50)
	userCtx := actor.Set(tenant.Set(ctx, "tenant-1"), actor.Actor{ID: "tenant-1", Type: actor.TypeUser})
	code, err := svc.IssueCode(userCtx, cl, redirect, challengeFor(verifier), nil)
	require.NoError(t, err)

	_, err = svc.Exchange(ctx, code, strings.Repeat("x", 50), cl.ClientID, redirect)
	require.ErrorIs(t, err, ErrInvalidGrant, "wrong PKCE verifier")
	_, err = svc.Exchange(ctx, code, verifier, cl.ClientID, redirect)
	require.ErrorIs(t, err, ErrInvalidGrant, "a failed attempt burns the code")

	code, err = svc.IssueCode(userCtx, cl, redirect, challengeFor(verifier), nil)
	require.NoError(t, err)
	g, err := svc.Exchange(ctx, code, verifier, cl.ClientID, redirect)
	require.NoError(t, err)
	assert.Equal(t, "ihr_test", g.Access)
	assert.Equal(t, "ihrr_test", g.Refresh)
	assert.Equal(t, "tenant-1", minter.tenant, "token belongs to the approving user")
	assert.Equal(t, "agent", minter.actorType)
	assert.Equal(t, "MCP · Claude Code", minter.name)

	_, err = svc.Exchange(ctx, code, verifier, cl.ClientID, redirect)
	require.ErrorIs(t, err, ErrInvalidGrant, "a code works once")
}

func TestRegister_RedirectRules(t *testing.T) {
	svc := NewService(newMem(), &fakeMinter{}, zap.NewNop())
	ok := []string{"https://claude.ai/api/mcp/auth_callback", "http://127.0.0.1:3333/cb", "http://localhost/cb"}
	bad := []string{"http://evil.example/cb", "javascript:alert(1)", "https://x.example/cb#frag", "", "myapp:/cb"}
	for _, u := range ok {
		_, err := svc.Register(context.Background(), "c", []string{u})
		require.NoError(t, err, u)
	}
	for _, u := range bad {
		_, err := svc.Register(context.Background(), "c", []string{u})
		require.ErrorIs(t, err, ErrInvalidRedirect, u)
	}
}

func TestRegister_CapsPendingClientsAndExpiry(t *testing.T) {
	mem := newMem()
	svc := NewService(mem, &fakeMinter{}, zap.NewNop())
	ctx := context.Background()

	cl, err := svc.Register(ctx, strings.Repeat("n", 500), []string{"https://claude.ai/cb"})
	require.NoError(t, err)
	assert.Len(t, []rune(cl.Name), maxClientName, "name is capped")
	require.NotNil(t, cl.ExpiresAt, "an unapproved client expires")

	_, err = svc.Register(ctx, "x", []string{"https://claude.ai/" + strings.Repeat("a", maxRedirectLen)})
	require.ErrorIs(t, err, ErrInvalidRedirect, "redirect URI length is capped")

	for i := 0; i < maxPendingClients; i++ {
		mem.clients[strconv.Itoa(i)] = &Client{ClientID: strconv.Itoa(i), ExpiresAt: &time.Time{}}
	}
	_, err = svc.Register(ctx, "x", []string{"https://claude.ai/cb"})
	require.ErrorIs(t, err, ErrTooManyClients)

	// Approval keeps the client: the expiry is cleared when a code is issued.
	userCtx := tenant.Set(ctx, "t1")
	_, err = svc.IssueCode(userCtx, cl, "https://claude.ai/cb", challengeFor(strings.Repeat("v", 50)), nil)
	require.NoError(t, err)
	assert.Nil(t, mem.clients[cl.ClientID].ExpiresAt)
}

// A grant approved while working in a shared tenant gives the client a token
// for that tenant that belongs to the person who approved, not to the tenant.
func TestExchange_TokenBelongsToTheApprover(t *testing.T) {
	minter := &fakeMinter{}
	svc := NewService(newMem(), minter, zap.NewNop())
	ctx := context.Background()
	redirect := "http://localhost:53120/callback"
	cl, err := svc.Register(ctx, "Claude Code", []string{redirect})
	require.NoError(t, err)
	verifier := strings.Repeat("v", 50)
	approver := actor.WithPerson(tenant.Set(ctx, "shared-1"), "alice")
	code, err := svc.IssueCode(approver, cl, redirect, challengeFor(verifier), nil)
	require.NoError(t, err)
	_, err = svc.Exchange(ctx, code, verifier, cl.ClientID, redirect)
	require.NoError(t, err)
	assert.Equal(t, "shared-1", minter.tenant)
	assert.Equal(t, "alice", minter.owner)
}

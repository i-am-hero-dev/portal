package signupnotice

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
)

type fakeUsers map[string]*model.User

func (f fakeUsers) FindByEmail(_ context.Context, email string) (*model.User, error) {
	if email == "broken@example.com" {
		return nil, errors.New("db down")
	}
	if u, ok := f[email]; ok {
		return u, nil
	}
	return nil, errx.NotFound("user not found")
}

type pushCall struct{ tenant, email, country string }

type fakePush struct{ calls []pushCall }

func (f *fakePush) NewUser(_ context.Context, tenantID, _, email, country string) error {
	f.calls = append(f.calls, pushCall{tenantID, email, country})
	return nil
}

type mail struct{ to, subject, body string }

type fakeMail struct{ sent []mail }

func (f *fakeMail) Send(_ context.Context, to, subject, body string) error {
	if to == "broken@example.com" {
		return errors.New("smtp refused")
	}
	f.sent = append(f.sent, mail{to, subject, body})
	return nil
}

func sample() *Input {
	return &Input{
		UserID: bson.NewObjectID().Hex(), Email: "new@example.com", DisplayName: "New",
		CreatedAt: time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC),
		Signup: model.Signup{
			Provider: "github", IP: "203.0.113.7", Country: "UA",
			Referrer: "https://news.example.com/post", UTMSource: "x",
		},
	}
}

// S1: the owner's devices get one push and the owner's address one mail that
// names the email, IP, country, referrer and utm_source.
func TestActivities_PushAndMailTheOwner(t *testing.T) {
	owner := &model.User{ID: bson.NewObjectID(), TenantID: "owner-tenant", Email: "owner@example.com"}
	p, m := &fakePush{}, &fakeMail{}
	a := &Activities{Owners: []string{"owner@example.com", "nobody@example.com"},
		Users: fakeUsers{"owner@example.com": owner}, Pusher: p, Mailer: m, Log: zap.NewNop()}
	in := sample()

	require.NoError(t, a.Push(context.Background(), in))
	require.Equal(t, []pushCall{{"owner-tenant", "new@example.com", "UA"}}, p.calls,
		"an owner address without an account here gets no push")

	require.NoError(t, a.Mail(context.Background(), in))
	require.Len(t, m.sent, 2, "every owner address gets the mail")
	require.Equal(t, "owner@example.com", m.sent[0].to)
	require.Equal(t, "iamhero: new user new@example.com", m.sent[0].subject)
	for _, want := range []string{"new@example.com", "203.0.113.7", "UA", "https://news.example.com/post", "utm_source", ">x<", "github", "2026-12-16 09:30"} {
		require.Contains(t, m.sent[0].body, want)
	}
}

// The owner's own first sign-in does not push the owner.
func TestActivities_OwnSignupIsNoNews(t *testing.T) {
	in := sample()
	id, err := bson.ObjectIDFromHex(in.UserID)
	require.NoError(t, err)
	p := &fakePush{}
	a := &Activities{Owners: []string{"new@example.com"},
		Users: fakeUsers{"new@example.com": {ID: id, TenantID: "t"}}, Pusher: p, Mailer: &fakeMail{}, Log: zap.NewNop()}
	require.NoError(t, a.Push(context.Background(), in))
	require.Empty(t, p.calls)
}

// S3: text from the visitor's browser comes out as text, not markup, and a
// line break in the email cannot add a mail header.
func TestNoticeMail_EscapesVisitorText(t *testing.T) {
	in := sample()
	in.DisplayName = `<img src=x onerror=alert(1)>`
	in.Signup.Referrer = `"><script>alert(1)</script>`
	var b bytes.Buffer
	require.NoError(t, NoticeMail(in, "").Render(context.Background(), &b))
	require.NotContains(t, b.String(), "<img src=x")
	require.NotContains(t, b.String(), "<script>")
	require.Contains(t, b.String(), "&lt;img src=x onerror=alert(1)&gt;")
	require.Equal(t, "iamhero: new user a@b.c  Bcc: x@y.z", headerSafe("iamhero: new user a@b.c\r\nBcc: x@y.z"))
}

// One owner's failing lookup does not fail the push once another owner got
// it (a retry would push that owner twice); with nobody pushed it fails, so
// Temporal retries.
func TestActivities_PushOwnersIndependently(t *testing.T) {
	owner := &model.User{ID: bson.NewObjectID(), TenantID: "owner-tenant"}
	p := &fakePush{}
	a := &Activities{Owners: []string{"owner@example.com", "broken@example.com"},
		Users: fakeUsers{"owner@example.com": owner}, Pusher: p, Mailer: &fakeMail{}, Log: zap.NewNop()}
	require.NoError(t, a.Push(context.Background(), sample()))
	require.Len(t, p.calls, 1)

	a.Owners = []string{"broken@example.com"}
	require.Error(t, a.Push(context.Background(), sample()), "nobody pushed: retry")
}

// Mail, like Push: one owner's failure does not make a retry mail the others
// again; with nobody mailed it fails so Temporal retries.
func TestActivities_MailOwnersIndependently(t *testing.T) {
	m := &fakeMail{}
	a := &Activities{Owners: []string{"owner@example.com", "broken@example.com"}, Mailer: m, Log: zap.NewNop()}
	require.NoError(t, a.Mail(context.Background(), sample()))
	require.Len(t, m.sent, 1)

	a.Owners = []string{"broken@example.com"}
	require.Error(t, a.Mail(context.Background(), sample()), "nobody mailed: retry")
}

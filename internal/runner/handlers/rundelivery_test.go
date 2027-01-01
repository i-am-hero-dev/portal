package handlers_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// aliceApp is a GitHub App that only alice installed. Its read token differs from
// the push token, so a test sees which one a route minted.
func aliceApp(t *testing.T) *svcmocks.AppGitHub {
	t.Helper()
	m := svcmocks.NewAppGitHub(t)
	use := func(alice bool) any {
		return mock.MatchedBy(func(u *ghinstall.Use) bool { return (u.TenantID == "alice") == alice })
	}
	token := func(value string) func(context.Context, *ghinstall.Use, string, string) (string, time.Time, error) {
		return func(context.Context, *ghinstall.Use, string, string) (string, time.Time, error) {
			return value, utc.Now().Add(time.Hour), nil
		}
	}
	e := m.EXPECT()
	e.RepoToken(anything, use(true), anything, anything).RunAndReturn(token("ghs_tok")).Maybe()
	e.RepoToken(anything, use(false), anything, anything).Return("", time.Time{}, errors.New("no access")).Maybe()
	e.ReadToken(anything, use(true), anything, anything).RunAndReturn(token("ghs_read")).Maybe()
	e.ReadToken(anything, use(false), anything, anything).Return("", time.Time{}, errors.New("no access")).Maybe()
	e.OpenPR(anything, anything, anything, anything, anything, anything, anything, anything).
		RunAndReturn(func(_ context.Context, _, owner, name, _, _, _, _ string) (int, string, error) {
			return 11, "https://github.com/" + owner + "/" + name + "/pull/11", nil
		}).Maybe()
	return m
}

// linkLog keeps the links added to tasks.
type linkLog struct {
	store *svcmocks.TaskLinks
	mu    sync.Mutex
	added []taskmodel.Link
}

func newLinkLog(t *testing.T) *linkLog {
	t.Helper()
	l := &linkLog{store: svcmocks.NewTaskLinks(t)}
	l.store.EXPECT().AddLink(anything, anything, anything).
		RunAndReturn(func(_ context.Context, _ string, link taskmodel.Link) (*taskmodel.Task, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.added = append(l.added, link)
			return nil, nil
		}).Maybe()
	return l
}

// attachLog keeps what was attached.
type attachLog struct {
	store *svcmocks.Attacher
	mu    sync.Mutex
	got   []string
}

// attachRule names what is stored for an upload, or refuses it.
type attachRule func(taskID bson.ObjectID, name string) (stored, kept string, err error)

// textFile accepts .md and .txt like the attachment service, which drops quotes, so
// the stored name can differ from the one sent.
func textFile(taskID bson.ObjectID, name string) (stored, kept string, err error) {
	if !strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".txt") {
		return "", "", errx.Validation("this file type is not allowed")
	}
	stored = strings.ReplaceAll(name, `"`, "")
	return stored, taskID.Hex() + "/" + stored, nil
}

// anyFile takes everything and keeps the names.
func anyFile(_ bson.ObjectID, name string) (stored, kept string, err error) { return name, name, nil }

func newAttachLog(t *testing.T, rule attachRule) *attachLog {
	t.Helper()
	l := &attachLog{store: svcmocks.NewAttacher(t)}
	l.store.EXPECT().Add(anything, anything, anything, anything).
		RunAndReturn(func(_ context.Context, taskID bson.ObjectID, name string, _ []byte) (string, error) {
			stored, kept, err := rule(taskID, name)
			if err != nil {
				return "", err
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			l.got = append(l.got, kept)
			return stored, nil
		}).Maybe()
	return l
}

// reviewLog keeps the reviews of a check run.
type reviewLog struct {
	store *svcmocks.Reviewer
	mu    sync.Mutex
	got   []*taskmodel.Review
	// saved runs when the review can be read.
	saved func()
}

func newReviewLog(t *testing.T) *reviewLog {
	t.Helper()
	l := &reviewLog{store: svcmocks.NewReviewer(t)}
	l.store.EXPECT().CreateReview(anything, anything, anything).
		RunAndReturn(func(_ context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.got = append(l.got, r)
			if l.saved != nil {
				l.saved()
			}
			return &taskmodel.Comment{}, nil
		}).Maybe()
	return l
}

// sealedSecrets gives every task of alice the same sealed secret.
func sealedSecrets(t *testing.T) *handlermocks.SecretSource {
	t.Helper()
	m := handlermocks.NewSecretSource(t)
	m.EXPECT().SealedFor(anything, anything, anything).Return(map[string]string{"API_KEY": "sealed-blob"}, nil).Maybe()
	return m
}

// reportsOf lists the comments that are in list at the time of the read.
func reportsOf(t *testing.T, list *[]*taskmodel.Comment) *svcmocks.Reports {
	t.Helper()
	m := svcmocks.NewReports(t)
	m.EXPECT().ListByTask(anything, anything).RunAndReturn(func(context.Context, string) ([]*taskmodel.Comment, error) {
		return *list, nil
	}).Maybe()
	return m
}

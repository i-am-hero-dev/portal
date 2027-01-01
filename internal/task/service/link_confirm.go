// Package service — link_confirm.go: the owner confirms a link an agent
// added, so agents may open it with vault_link (HERO-274).
package service

import (
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var _ task.LinkConfirmer = (*TaskService)(nil)

// linkConfirmStorage is the one storage call this needs. It is asserted at
// call time instead of added to task.Storage, so the storage test doubles in
// other packages stay as they are.
type linkConfirmStorage interface {
	ConfirmLink(ctx context.Context, taskID bson.ObjectID, url, person string) error
}

// errNoConfirm is returned when the storage cannot confirm links (a test double).
var errNoConfirm = errors.New("link storage cannot confirm links")

// ConfirmLink marks the link with this URL as the owner's. An agent or the
// system may not do it: that would let an agent unlock a vault file it
// linked itself.
func (s *TaskService) ConfirmLink(ctx context.Context, taskID, url string) (*model.Task, error) {
	if actedByAgent(ctx) {
		return nil, errx.Forbidden("only you can confirm a link an agent added")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	st, ok := s.storage.(linkConfirmStorage)
	if !ok {
		return nil, errNoConfirm
	}
	url = strings.TrimSpace(url)
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if t.HasOthersVaultLink(url, person(ctx)) {
		return nil, errx.Forbidden("this link opens a file in another member's vault; only they can confirm it")
	}
	if err := st.ConfirmLink(ctx, oid, url, person(ctx)); err != nil {
		return nil, err
	}
	return s.reloadAfterLinkChange(ctx, oid, nil)
}

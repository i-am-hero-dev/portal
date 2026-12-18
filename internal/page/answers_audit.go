package page

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// AuditLog is the part of the audit log the answers use: write an entry per
// saved answer, read the newest ones of a task. The audit storage implements it.
type AuditLog interface {
	Insert(ctx context.Context, a *auditmodel.Audit)
	List(ctx context.Context, f *auditmodel.Filter) ([]*auditmodel.AuditEntry, int64, error)
}

// WithAudit records every saved answer in the audit log. Answers keep only
// the last value, so this is the only trace of what was typed before.
func (s *Service) WithAudit(a AuditLog) *Service {
	s.audit = a
	return s
}

const (
	// auditResource names the entries of saved answers in the audit log.
	auditResource = "page_answer"
	// auditValueRunes cuts the value in an entry: the log shows that a field
	// changed and roughly to what, it is not a second copy of the answers.
	auditValueRunes = 80
	// AnswerLogLimit is how many entries the task's History tab lists.
	AnswerLogLimit = 30
)

// auditAnswer writes the audit entry of one saved answer. Without an audit
// log (tests, a hub that has none) it does nothing.
func (s *Service) auditAnswer(ctx context.Context, p *Page, field, value string, existed bool) {
	if s.audit == nil {
		return
	}
	action := auditmodel.ActionInsert
	if existed {
		action = auditmodel.ActionUpdate
	}
	s.audit.Insert(ctx, &auditmodel.Audit{
		From:           p.Title,
		To:             field + " = " + cutRunes(value, auditValueRunes),
		ObjectResource: auditResource,
		ObjectAction:   action,
		UserID:         actor.OwnerOr(ctx, tenant.MustGet(ctx)),
		// The task is the object: its History tab lists the entries by it.
		ObjectID: p.TaskID.Hex(),
	})
}

// cutRunes shortens s to n runes with an ellipsis.
func cutRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// AnswerLogItem is one line of the History tab's list of saved answers.
type AnswerLogItem struct {
	Page    string
	Change  string
	Created bool
	At      time.Time
}

// AnswerLog lists the newest saved answers of a task, newest first. The audit
// storage filters by the tenant in ctx.
func (s *Service) AnswerLog(ctx context.Context, taskID bson.ObjectID) ([]AnswerLogItem, error) {
	if s.audit == nil {
		return nil, nil
	}
	rows, _, err := s.audit.List(ctx, &auditmodel.Filter{ObjectResource: auditResource, ObjectID: taskID.Hex(), PerPage: AnswerLogLimit})
	if err != nil {
		return nil, fmt.Errorf("list answer log: %w", err)
	}
	out := make([]AnswerLogItem, 0, len(rows))
	for _, r := range rows {
		from, _ := r.From.(string) //nolint:errcheck // not a string: shown empty
		to, _ := r.To.(string)     //nolint:errcheck // not a string: shown empty
		out = append(out, AnswerLogItem{Page: from, Change: to, Created: r.ObjectAction == auditmodel.ActionInsert, At: r.CreatedAt})
	}
	return out, nil
}

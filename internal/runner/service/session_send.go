package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	// MaxMessage is the longest message a person can send, in bytes.
	MaxMessage = 16 << 10
	// commandWait is how long a message waits for the runner to take it.
	// After that it is not sent: an old instruction could do harm.
	commandWait = 5 * time.Minute
	// ByMCP marks a retry asked for with the owner's token.
	ByMCP = "mcp"
)

// WebCommand is a message, or a retry when Text is empty, sent from the
// session page. ID and Epoch are the ones the page was drawn with: sending the
// form twice is one command, and an old page cannot reach a newer lease.
type WebCommand struct {
	Run, ID, Text string
	Epoch         int64
	IP, Device    string
}

// commandAudit is the audit record; the text stays with the session.
type commandAudit struct {
	Command string `bson:"command" json:"command"`
	Kind    string `bson:"kind" json:"kind"`
	IP      string `bson:"ip,omitempty" json:"ip,omitempty"`
	Device  string `bson:"device,omitempty" json:"device,omitempty"`
}

// SendOnWeb queues a person's message to the running agent.
func (s SessionCommands) SendOnWeb(ctx context.Context, c WebCommand) error {
	c.Text = strings.TrimSpace(strings.ReplaceAll(c.Text, "\r\n", "\n"))
	if c.Text == "" {
		return errx.Validation("Write a message first.")
	}
	if len(c.Text) > MaxMessage {
		return errx.Validation("The message is too long. Shorten it to about 8,000 characters.")
	}
	return s.onWeb(ctx, &c, proto.CommandSteer)
}

// RetryOnWeb asks the runner to continue a session that lost its agent.
func (s SessionCommands) RetryOnWeb(ctx context.Context, c WebCommand) error {
	c.Text = ""
	return s.onWeb(ctx, &c, proto.CommandRetry)
}

// RetryByToken is RetryOnWeb for the owner's MCP token, on the task's newest
// run. The caller has checked that the token is the owner's: an agent must not
// restart sessions, its own included.
func (s SessionCommands) RetryByToken(ctx context.Context, run bson.ObjectID) error {
	r, err := s.visible(ctx, run)
	if err != nil {
		return err
	}
	return s.enqueue(proto.WithLeaseEpoch(ctx, r.LeaseEpoch), r, proto.CommandRetry, ByMCP, &WebCommand{ID: bson.NewObjectID().Hex()})
}

func (s SessionCommands) onWeb(ctx context.Context, c *WebCommand, kind string) error {
	person := actor.Person(ctx)
	if person == "" || areascope.From(ctx) != nil {
		return errx.Forbidden("only a signed-in member without an area limit can write to a session")
	}
	oid, err := bson.ObjectIDFromHex(c.Run)
	if err != nil {
		return runner.ErrRunNotFound
	}
	if _, err = bson.ObjectIDFromHex(c.ID); err != nil || c.ID == c.Run {
		return errx.Validation("invalid message id")
	}
	r, err := s.visible(ctx, oid)
	if err != nil {
		return err
	}
	ctx = proto.WithLeaseEpoch(ctx, c.Epoch)
	// Only the epoch here: refusal explains an offline runner in its own
	// words, and the write checks the whole lease again.
	if c.Epoch <= 0 || c.Epoch != r.LeaseEpoch {
		return errx.Conflict("This page is out of date: the runner's lease changed. Nothing was sent.")
	}
	return s.enqueue(ctx, r, kind, person, c)
}

// visible reads the run only if the caller may see its task and owns the run.
func (s SessionCommands) visible(ctx context.Context, id bson.ObjectID) (*model.Run, error) {
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil {
		return nil, err
	}
	if _, err = s.Tasks.GetByID(ctx, r.TaskID.Hex()); err != nil {
		return nil, err
	}
	if err = requireRunOwner(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (s SessionCommands) enqueue(ctx context.Context, r *model.Run, kind, by string, c *WebCommand) error {
	if sent, err := s.alreadySent(ctx, r, kind, c); err != nil || sent {
		return err
	}
	if err := s.refusal(ctx, r, kind); err != nil {
		return err
	}
	_, err := s.Store.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandEnqueue, ID: c.ID, Kind: kind, Text: c.Text, By: by, Expires: utc.Now().Add(commandWait)})
	if err != nil {
		// The session may have ended, or the same form arrived twice, since
		// the checks above: say what is true now.
		if sent, e := s.alreadySent(ctx, r, kind, c); e == nil && sent {
			return nil
		}
		if fresh, e := s.Runs.Get(ctx, r.TenantID, r.ID); e == nil {
			if why := s.refusal(ctx, fresh, kind); why != nil {
				return why
			}
		}
		if errors.Is(err, runner.ErrRunNotFound) {
			return errx.Conflict("The session changed a moment ago. Nothing was sent.")
		}
		return err
	}
	if s.Audit != nil {
		s.Audit.Insert(ctx, &auditmodel.Audit{
			ObjectResource: "session_command", ObjectAction: auditmodel.ActionInsert, ObjectID: r.ID.Hex(), UserID: by,
			To: &commandAudit{Command: c.ID, Kind: kind, IP: c.IP, Device: c.Device},
		})
	}
	s.changed(r)
	return nil
}

// alreadySent recognises a form that was sent twice.
func (s SessionCommands) alreadySent(ctx context.Context, r *model.Run, kind string, c *WebCommand) (bool, error) {
	list, _, err := s.Store.SentCommands(ctx, r)
	if err != nil {
		return false, err
	}
	for i := range list {
		if list[i].ID != c.ID {
			continue
		}
		if list[i].Kind != kind || list[i].Text != c.Text {
			return false, errx.Conflict("Your earlier text was already sent, see the list below. Press Send to send this one as a new message.")
		}
		return true, nil
	}
	return false, nil
}

// refusal is the immediate answer for a session that cannot take the command:
// unlike an uncertain one, nothing was queued.
func (s SessionCommands) refusal(ctx context.Context, r *model.Run, kind string) error {
	offline, err := s.offline(ctx, r)
	if err != nil {
		return err
	}
	why := r.MessageBlock(offline)
	if kind == proto.CommandRetry {
		why = r.RetryBlock(offline)
	}
	if why != "" {
		return errx.Conflict(why + " Nothing was sent.")
	}
	return nil
}

func (s SessionCommands) offline(ctx context.Context, r *model.Run) (bool, error) {
	if r.RunnerID == nil {
		return true, nil
	}
	m, err := s.Runners.FindByID(ctx, *r.RunnerID)
	if errors.Is(err, runner.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return !m.Online(utc.Now()), nil
}

func (s SessionCommands) changed(r *model.Run) {
	if s.Notify != nil {
		s.Notify.SessionChanged(r.TenantID, r.TaskID.Hex())
	}
}

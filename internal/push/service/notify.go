package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// sendTimeout bounds one request to a push service.
const sendTimeout = 10 * time.Second

// Payload is what the service worker receives. It never carries a task
// description, a comment or any secret: title, a short line and a same-origin path.
type Payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL is a same-origin path; the service worker refuses anything else.
	URL string `json:"url"`
	// Tag makes a newer notification replace an older one of the same run.
	Tag string `json:"tag"`
}

// Result says how many devices took a push, which were dropped as gone and which failed.
type Result struct {
	Sent, Gone, Failed int
	// Unknown is how many of Failed may have been delivered after all: the
	// push service got the request and did not answer.
	Unknown int
}

// SendTest pushes a test notification to all of the user's devices.
func (s *Service) SendTest(ctx context.Context, userID string) (Result, error) {
	if !s.Enabled() {
		return Result{}, push.ErrDisabled
	}
	subs, err := s.store.ListByUser(ctx, userID)
	if err != nil {
		return Result{}, err
	}
	if len(subs) == 0 {
		return Result{}, push.ErrNoDevices
	}
	return s.dispatch(ctx, subs, Payload{Title: "iamhero test", Body: "Push notifications work on this device.", URL: "/", Tag: "test"}), nil
}

// AgentWaiting tells the devices of the run's owner that it waits for them.
// agent is the machine's name; taskKey and title come from the run. It returns
// an error only when the device list cannot be read (the caller may retry).
func (s *Service) AgentWaiting(ctx context.Context, userID, runID, agent, taskKey, title string) error {
	if agent == "" {
		agent = "An agent"
	}
	return s.NotifyUser(ctx, userID, Payload{
		Title: truncate(agent+" is waiting", 80),
		Body:  truncate(taskKey+" "+title, 120),
		URL:   taskPath(taskKey),
		Tag:   "run-" + runID,
	})
}

// ReviewMissing tells a person that no reviewer looked at a task's change, so
// merging or closing it may wait for them.
func (s *Service) ReviewMissing(ctx context.Context, userID, taskKey, why string, waits bool) error {
	body := "The review was only advice: " + why
	if waits {
		body = "It waits for you: " + why
	}
	return s.NotifyUser(ctx, userID, Payload{
		Title: truncate(taskKey+" has no reviewer", 80),
		Body:  truncate(body, 120),
		URL:   taskPath(taskKey),
		Tag:   "review-" + taskKey,
	})
}

// taskPath is the page a notification opens: /t/KEY. A key that does not look
// like one (it cannot happen for a real task) falls back to the home page
// rather than putting arbitrary text into a URL.
func taskPath(key string) string {
	if !taskkey.Valid(key) {
		return "/"
	}
	return "/t/" + key
}

// dispatch sends one payload to every device. 404/410 mean the browser
// dropped the subscription: it is deleted so the list does not rot.
func (s *Service) dispatch(ctx context.Context, subs []*model.Subscription, p Payload) Result {
	body, err := json.Marshal(p)
	if err != nil { // a struct of strings cannot fail; guard anyway
		logctx.L(ctx, s.log).Error("marshal push payload", zap.Error(err))
		return Result{Failed: len(subs)}
	}
	var res Result
	for _, sub := range subs {
		sctx, cancel := context.WithTimeout(ctx, sendTimeout)
		status, err := s.sender.Send(sctx, sub, body)
		cancel()
		switch {
		case status == http.StatusGone || status == http.StatusNotFound:
			res.Gone++
			if ferr := s.store.Forget(ctx, sub.ID); ferr != nil {
				logctx.L(ctx, s.log).Warn("forget gone push subscription", zap.String("id", sub.ID.Hex()), zap.Error(ferr))
			}
		case err != nil || status >= 300:
			res.Failed++
			if errors.Is(err, push.ErrOutcomeUnknown) {
				res.Unknown++
			}
			// Never log the endpoint: it is a capability URL.
			logctx.L(ctx, s.log).Warn("push send failed", zap.String("id", sub.ID.Hex()), zap.Int("status", status), zap.Error(err))
		default:
			res.Sent++
		}
	}
	return res
}

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/safehttp"
)

var _ push.Sender = (*VAPID)(nil)

// VAPID sends through the browser vendors' push services, signing with the
// app's VAPID key pair. The HTTP client is the SSRF-safe one: it re-checks the
// resolved IP at dial time (DNS rebinding) and follows no redirects, on top of
// the endpoint check at subscribe time.
type VAPID struct {
	public, private, subject string
	client                   *http.Client
}

// NewVAPID creates the sender. subject is "mailto:you@example.com" or an https URL.
func NewVAPID(public, private, subject string) *VAPID {
	return &VAPID{public: public, private: private, subject: subject, client: safehttp.NewClient(15 * time.Second)}
}

// Send delivers one payload; it returns the push service's status.
func (v *VAPID) Send(ctx context.Context, sub *model.Subscription, payload []byte) (int, error) {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(i httptrace.WroteRequestInfo) { wrote.Store(i.Err == nil) },
	})
	res, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: sub.Endpoint, Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth}},
		&webpush.Options{
			HTTPClient: v.client, Subscriber: jwtSubject(v.subject), VAPIDPublicKey: v.public, VAPIDPrivateKey: v.private,
			// A waiting agent is stale news after an hour: let the push service drop it then.
			TTL: 3600, Urgency: webpush.UrgencyHigh,
		})
	if err != nil && wrote.Load() {
		return 0, fmt.Errorf("send web push: %w: %w", push.ErrOutcomeUnknown, err)
	}
	if err != nil {
		return 0, fmt.Errorf("send web push: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode, nil
}

// jwtSubject drops a "mailto:" prefix: webpush-go v1.4 adds one to anything
// that is not an https URL, and "mailto:mailto:..." makes Apple's push service
// answer 403 BadJwtToken.
func jwtSubject(s string) string { return strings.TrimPrefix(s, "mailto:") }

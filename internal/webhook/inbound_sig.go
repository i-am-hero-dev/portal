package webhook

import (
	"strconv"
	"time"

	"iamhero.dev/pkg/errx"
	sigpkg "iamhero.dev/pkg/signature"
	"iamhero.dev/pkg/utc"
)

// Replay protection for inbound hooks (HERO-265). A signed body alone can be
// captured on the wire (or from a proxy log) and posted again forever. The
// sender therefore adds X-Iamhero-Timestamp (unix seconds) and signs
//
//	HMAC-SHA256(secret, timestamp + "." + body)
//
// The hub rejects a timestamp more than inboundWindow away from its clock, so
// a captured request is useless after five minutes.
const (
	// TimestampHeader carries the unix-seconds time the sender signed.
	TimestampHeader = "X-Iamhero-Timestamp"
	inboundWindow   = 5 * time.Minute
)

// LegacySignatureUntil is when signatures without a timestamp stop being
// accepted: one week after replay protection shipped, so senders written
// against the old scheme have time to move. After it, a request without
// X-Iamhero-Timestamp is refused. Accepting one logs a warning.
var LegacySignatureUntil = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

// errStaleTimestamp is the 401 for a timestamp outside the window. It is a
// separate message so a sender with a wrong clock can find out why.
var errStaleTimestamp = errx.Unauthorized("X-Iamhero-Timestamp is more than 5 minutes from server time")

// SignTimestamped returns the X-Iamhero-Signature value for body sent at ts.
func SignTimestamped(secret, ts string, body []byte) string {
	signed := make([]byte, 0, len(ts)+1+len(body))
	signed = append(signed, ts...)
	signed = append(signed, '.')
	signed = append(signed, body...)
	return sigpkg.Sign([]byte(secret), signed)
}

// checkSignature validates an inbound request against the hook secret.
// legacy reports that the old body-only scheme was used (for logging).
func checkSignature(secret []byte, body []byte, signature, ts string) (legacy bool, err error) {
	if ts == "" {
		if !utc.Now().Before(LegacySignatureUntil) || !sigpkg.Valid(secret, body, signature) {
			return false, ErrBadSignature
		}
		return true, nil
	}
	sec, perr := strconv.ParseInt(ts, 10, 64)
	if perr != nil {
		return false, ErrBadSignature
	}
	// Check the MAC first: a stale-but-genuine timestamp is reported as such,
	// an unauthenticated caller only ever learns "bad signature".
	if !sigpkg.Valid(secret, []byte(ts+"."+string(body)), signature) {
		return false, ErrBadSignature
	}
	age := utc.Now().Sub(time.Unix(sec, 0))
	if age > inboundWindow || age < -inboundWindow {
		return false, errStaleTimestamp
	}
	return false, nil
}

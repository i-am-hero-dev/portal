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

// checkSignature validates an inbound request against the hook secret. A
// request without X-Iamhero-Timestamp is refused: the old body-only scheme
// could be replayed forever.
func checkSignature(secret []byte, body []byte, signature, ts string) error {
	sec, perr := strconv.ParseInt(ts, 10, 64)
	if ts == "" || perr != nil {
		return ErrBadSignature
	}
	// Check the MAC first: a stale-but-genuine timestamp is reported as such,
	// an unauthenticated caller only ever learns "bad signature".
	if !sigpkg.Valid(secret, []byte(ts+"."+string(body)), signature) {
		return ErrBadSignature
	}
	age := utc.Now().Sub(time.Unix(sec, 0))
	if age > inboundWindow || age < -inboundWindow {
		return errStaleTimestamp
	}
	return nil
}

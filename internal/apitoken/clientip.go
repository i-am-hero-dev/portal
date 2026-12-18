package apitoken

import "context"

type clientIPKey struct{}

// WithClientIP puts the request's client address in ctx so Authenticate can
// record where a token was last used from (HERO-266) without changing its
// signature for every caller.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// ClientIP returns the address set by WithClientIP, or "".
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}

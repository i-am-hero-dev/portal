package auth

import "context"

type clientIPKey struct{}

// WithClientIP carries the caller's IP to the service so it can rate-limit
// magic-link requests per IP without widening every interface method. The
// handler sets it; a missing IP is treated as "unknown" and still limited.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// ClientIP returns the IP set by WithClientIP, or "" when there is none.
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}

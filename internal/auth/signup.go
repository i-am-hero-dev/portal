package auth

import (
	"context"

	"iamhero.dev/internal/auth/model"
)

type signupKey struct{}

// WithSignup carries where the visitor came from (IP, country, referrer,
// utm) from the sign-in handler to the service, which stores it on a user it
// creates. Like WithClientIP, it avoids widening every interface method.
func WithSignup(ctx context.Context, s *model.Signup) context.Context {
	return context.WithValue(ctx, signupKey{}, *s)
}

// SignupFrom returns the context's signup details, or an empty one.
func SignupFrom(ctx context.Context) model.Signup {
	s, _ := ctx.Value(signupKey{}).(model.Signup)
	return s
}

// SignupHook is told about every user the service creates, after the user is
// stored. The hub starts the owner's "new user" notice from it. An error is
// logged by the service and never fails the sign-in.
type SignupHook func(ctx context.Context, u *model.User) error

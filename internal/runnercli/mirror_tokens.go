package runnercli

import "context"

// pullTokens is a hub that hands out read-only repo tokens.
type pullTokens interface {
	PullToken(ctx context.Context, runID, repo string) (string, error)
}

// mirrorTokens fetches mirrors with a read-only token when the hub client
// has one (the real Client does); test hubs fall back to the push token.
func (l *Loop) mirrorTokens() RepoTokens {
	if p, ok := l.Hub.(pullTokens); ok {
		return p.PullToken
	}
	return l.Hub.PushToken
}

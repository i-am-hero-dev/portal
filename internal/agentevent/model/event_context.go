package model

import "go.mongodb.org/mongo-driver/v2/bson"

// HookContext is what the hook script added to the payload (_iamhero): the git
// remote, the branch and the folders. It arrives as a plain map and comes back
// from the database as bson.M or bson.D.
func (e *Event) HookContext() bson.M {
	switch v := e.Payload["_iamhero"].(type) {
	case map[string]any:
		return v
	case bson.M:
		return v
	case bson.D:
		out := make(bson.M, len(v))
		for _, f := range v {
			out[f.Key] = f.Value
		}
		return out
	}
	return nil
}

// GitBranch is the branch the session was on, "" when not reported.
func (e *Event) GitBranch() string {
	b, _ := e.HookContext()["git_branch"].(string)
	return b
}

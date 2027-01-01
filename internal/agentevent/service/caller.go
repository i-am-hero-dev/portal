package service

import (
	"context"
	"strings"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
)

// nameCaller asks the storage to record which MCP calls are the session's own.
// The session is of the token that reported it first; the word of another
// token does not count. Nothing is asked when it is already recorded, so most
// events cost no extra write.
//
// The end of a turn or of the session says nothing new: the process may have
// exited before its hook looked, and an older plugin then names the session
// whose tool started this one.
func nameCaller(ctx context.Context, sess *model.Session, h *model.Hook, upd *model.SessionUpdate) {
	token, _, _ := strings.Cut(actor.FromContext(ctx, "").ID, "#")
	caller := model.MCPCaller(token + "#" + h.MCPSession)
	if h.HookEvent == model.HookStop || h.HookEvent == model.HookSessionEnd {
		caller = ""
	}
	if sess != nil && sess.TokenID != "" && (sess.TokenID != token || caller == "" || sess.MadeBy(caller)) {
		return
	}
	upd.TokenID, upd.MCPCaller = token, caller
}

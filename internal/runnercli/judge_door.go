package runnercli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A session in a terminal (Open Claude, Resume, Take over) asks its judge
// through a hook: Claude Code runs `iamhero permission-judge <socket>` for each
// permission request, and that asks the runner behind the socket. Claude shows
// its own dialog meanwhile. No answer leaves the dialog to the owner.

const (
	// hookTime is how long Claude Code waits for the hook, in seconds: the
	// judge and the two calls to the hub fit in it.
	hookTime    = 60
	maxHookLine = 1 << 20
)

// judgeLedger is the part of the hub a judge records its decisions on.
type judgeLedger interface {
	SessionApprovals(ctx context.Context, run string, q *proto.ApprovalExchange) (proto.ApprovalReply, error)
}

// hookRequest is what Claude Code gives a PermissionRequest hook.
type hookRequest struct {
	Model string          `json:"model"`
	Tool  string          `json:"tool_name"`
	Input json.RawMessage `json:"tool_input"`
	Cwd   string          `json:"cwd"`
}

// judgeDoor answers the hook of one terminal session.
type judgeDoor struct {
	hub     judgeLedger
	judge   *judge
	run     *proto.Run
	session string
	folder  string
	// busy is told when the judge starts and ends with a request; settled:
	// the session goes on without the owner.
	busy func(on, settled bool)

	ln  net.Listener
	dir string
}

// open listens in a private folder with a short name: a socket's path is
// limited to about 100 bytes.
func (d *judgeDoor) open(ctx context.Context) error {
	dir, err := os.MkdirTemp("/tmp", "ihj-")
	if err != nil {
		return fmt.Errorf("folder of the judge's socket: %w", err)
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(dir, "judge.sock"))
	if err != nil {
		return errors.Join(fmt.Errorf("listen for the hook: %w", err), os.RemoveAll(dir))
	}
	d.dir, d.ln = dir, ln
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return // closed with the session
			}
			go d.serve(ctx, conn)
		}
	}()
	return nil
}

func (d *judgeDoor) close() {
	if err := errors.Join(d.ln.Close(), os.RemoveAll(d.dir)); err != nil {
		zap.L().Warn("close the judge's socket", zap.String("run", d.run.ID), zap.Error(err))
	}
}

// settings makes Claude Code run the hook.
func (d *judgeDoor) settings(binary string) (string, error) {
	hook := map[string]any{"type": "command", "command": shellQuote(binary) + " permission-judge " + shellQuote(filepath.Join(d.dir, "judge.sock")), "timeout": hookTime}
	raw, err := json.Marshal(map[string]any{"hooks": map[string]any{"PermissionRequest": []any{map[string]any{"matcher": "*", "hooks": []any{hook}}}}})
	return string(raw), err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (d *judgeDoor) serve(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if conn.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		return
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxHookLine)).ReadBytes('\n')
	if err != nil || conn.SetReadDeadline(time.Time{}) != nil {
		return
	}
	var q hookRequest
	if json.Unmarshal(line, &q) != nil || q.Tool == "" {
		return
	}
	ctx, cancel := context.WithTimeout(proto.WithLeaseEpoch(ctx, d.run.LeaseEpoch), (hookTime-5)*time.Second)
	defer cancel()
	go func() {
		// The hook sends nothing more: the end of the stream means Claude ended
		// it, because the owner has answered.
		if _, rerr := io.Copy(io.Discard, conn); rerr != nil {
			zap.L().Debug("the hook is gone", zap.Error(rerr))
		}
		cancel()
	}()
	d.busy(true, false)
	answer := d.decide(ctx, &q)
	d.busy(false, len(answer) > 0)
	if len(answer) == 0 {
		return
	}
	if _, err = conn.Write(answer); err != nil {
		zap.L().Warn("the judge's answer did not reach the session", zap.String("run", d.run.ID), zap.Error(err))
	}
}

// decide returns what the hook prints, nil to leave the dialog to the owner.
func (d *judgeDoor) decide(ctx context.Context, q *hookRequest) []byte {
	reply, err := d.exchange(ctx, &proto.ApprovalExchange{Op: proto.ApprovalRules})
	if err != nil || reply.Judge == nil || !readable(reply.Rules) {
		if err != nil {
			zap.L().Warn("approval rules unavailable; the owner decides", zap.String("run", d.run.ID), zap.Error(err))
		}
		return nil
	}
	var v verdict
	if rule, _, ok := ruleDecision(ctx, reply.Rules, &agent.Approval{Tool: q.Tool, Input: q.Input}); ok {
		v = verdict{Decision: model.Deny, Reason: "a project rule: " + rule}
	} else {
		v = d.judge.decide(ctx, &judgeCase{Tool: q.Tool, Input: q.Input, Folder: d.folder, TaskTitle: reply.Judge.Title, Description: reply.Judge.Text, AgentModel: q.Model, TaskBranch: reply.Judge.Branch, Repos: reply.Judge.Repos, Cwd: q.Cwd})
	}
	if ctx.Err() != nil {
		return nil // the owner was faster
	}
	// A hook has no request id, so each request gets one here.
	handle, err := approvalHandle(d.run.ID, d.session, d.run.LeaseEpoch, nil, &agent.Approval{ID: newUUID(), Tool: q.Tool, Input: q.Input})
	if err != nil {
		return nil
	}
	if _, err = d.exchange(ctx, &proto.ApprovalExchange{Op: proto.ApprovalJudge, Handle: handle, Tool: q.Tool, Decision: v.Decision, Model: v.Model, Reason: v.Reason}); err != nil {
		zap.L().Warn("the judge's decision is not recorded; the owner decides", zap.String("run", d.run.ID), zap.Error(err))
		return nil
	}
	return hookAnswer(v)
}

func (d *judgeDoor) exchange(ctx context.Context, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
	q.Session = d.session
	var reply proto.ApprovalReply
	// A rate limit is no answer: it is waited out as long as the hook waits.
	err := outlastLimit(ctx, func() (e error) {
		reply, e = d.hub.SessionApprovals(tryFor(ctx, 4*time.Second), d.run.ID, q)
		return e
	})
	return reply, err
}

// hookAnswer is the decision in Claude Code's words; nil = the owner's.
func hookAnswer(v verdict) []byte {
	decision := map[string]string{"behavior": "allow"}
	switch v.Decision {
	case model.Allow:
	case model.Deny:
		decision = map[string]string{"behavior": "deny", "message": deniedByJudge(v.Reason)}
	default:
		return nil
	}
	raw, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": decision}})
	if err != nil {
		return nil
	}
	return raw
}

// PermissionJudge is the hook itself: it passes the request on and prints the
// answer. Whatever fails, it says nothing and the dialog stays.
func PermissionJudge(ctx context.Context, socket string, in io.Reader, out io.Writer) error {
	raw, err := io.ReadAll(io.LimitReader(in, maxHookLine))
	if err != nil {
		return fmt.Errorf("read the request: %w", err)
	}
	var q hookRequest
	if err = json.Unmarshal(raw, &q); err != nil {
		return fmt.Errorf("read the request: %w", err)
	}
	line, err := json.Marshal(q)
	if err != nil {
		return err
	}
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("the runner is not there: %w", err)
	}
	defer conn.Close()
	if _, err = conn.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("ask the runner: %w", err)
	}
	answer, err := io.ReadAll(io.LimitReader(conn, maxHookLine))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	_, err = out.Write(answer)
	return err
}

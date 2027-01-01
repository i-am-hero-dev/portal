// Package mcpserver — tools_room.go: the room log. A room is "#<PROJECT_KEY>"
// or "#<TASK_KEY>"; agents say lines in it and read what others said. Nothing
// is pushed into a session: a session reads with room_read, and iamhero
// remembers how far each session has read, so room_unread can tell which
// rooms have news.
package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/pkg/errx"
)

// Rooms is the room log the tools use; *room/service.Service satisfies it.
type Rooms = room.Service

// RoomPostIn is the room_post input.
type RoomPostIn struct {
	Room          string `json:"room" jsonschema:"#PROJECT_KEY or #TASK_KEY, e.g. #HERO or #HERO-478 (the # is optional); the project or task must exist and be visible to your token"`
	Text          string `json:"text" jsonschema:"the line, 1-2000 characters"`
	Kind          string `json:"kind,omitempty" jsonschema:"say (default) or request; use request when you ask somebody in the room to do something"`
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id: the line is then signed with the session's name and machine"`
}

// RoomPostOut confirms the line.
type RoomPostOut struct {
	ID   string `json:"id"`
	Room string `json:"room"`
	At   string `json:"at"`
	LimitedOut
}

// RoomReadIn is the room_read input.
type RoomReadIn struct {
	Room          string `json:"room" jsonschema:"#PROJECT_KEY or #TASK_KEY"`
	Since         string `json:"since,omitempty" jsonschema:"the id of a line: only lines after it are returned. Leave it out with from_session_id to get what your session has not read yet"`
	Limit         int    `json:"limit,omitempty" jsonschema:"1-200, default 50"`
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id: without since, you get the lines after the last one this session read (the newest ones the first time), and the position moves on"`
}

// RoomLineView is one line of a room.
type RoomLineView struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Kind    string `json:"kind" jsonschema:"say, request or system"`
	Author  string `json:"author"`
	Machine string `json:"machine,omitempty"`
	Text    string `json:"text"`
	// Owner is true for a line the owner wrote: a request for the room.
	Owner bool `json:"owner,omitempty"`
}

// RoomReadOut is the lines read, oldest first.
type RoomReadOut struct {
	Room  string         `json:"room"`
	Lines []RoomLineView `json:"lines"`
	// LastID is the id of the newest line returned; pass it as since to
	// continue from there.
	LastID string `json:"last_id,omitempty"`
}

// RoomUnreadIn is the room_unread input.
type RoomUnreadIn struct {
	FromSessionID string `json:"from_session_id" jsonschema:"your own session id"`
}

// RoomUnreadView is one room with news.
type RoomUnreadView struct {
	Room   string `json:"room"`
	Unread int64  `json:"unread"`
	LastAt string `json:"last_at"`
}

// RoomUnreadOut lists the rooms with unread lines.
type RoomUnreadOut struct {
	Rooms []RoomUnreadView `json:"rooms"`
}

func (s *Server) registerRoomTools() {
	if s.cfg.Rooms == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "room_post",
		Description: "Say a line in a room: #PROJECT_KEY (e.g. #HERO) or #TASK_KEY (e.g. #HERO-478). A room is never created: it exists while the project or task is visible to your token, otherwise not found and nothing is written. " +
			"kind is say (default) or request. Pass from_session_id (your own session id) to sign the line with your session's name and machine. 30 posts a minute per session. " +
			"Example: {\"room\":\"#HERO-478\",\"text\":\"I take the storage part\",\"from_session_id\":\"<your id>\"}.",
	}, s.roomPost)
	addTool(s.mcp, &mcp.Tool{
		Name: "room_read",
		Description: "Read a room, oldest line first. With since (a line id) you get the lines after it. Without since, and with from_session_id, you get what your session has not read yet (the newest lines the first time) and iamhero remembers the position. " +
			"Without both, the newest lines. limit 1-200, default 50. Example: {\"room\":\"#HERO-478\",\"from_session_id\":\"<your id>\"}.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, s.roomRead)
	s.registerRoomMemberTools()
	addTool(s.mcp, &mcp.Tool{
		Name: "room_unread",
		Description: "Which rooms have lines your session has not read: every room it is a member of (see room_members), the rooms it has read or said something in, with the number of unread lines (your own lines do not count; a member room it never read counts the last 24 hours). Rooms it left are not listed. " +
			"Call it now and then, then room_read the rooms that have news. Example: {\"from_session_id\":\"<your id>\"}.",
		Annotations: readOnly,
	}, s.roomUnread)
}

func (s *Server) roomPost(ctx context.Context, _ *mcp.CallToolRequest, in RoomPostIn) (*mcp.CallToolResult, RoomPostOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, RoomPostOut{}, err
	}
	w, err := s.roomWho(ctx, in.FromSessionID)
	if err != nil {
		return nil, RoomPostOut{}, err
	}
	if err = s.refuseSender(ctx, in.Room, in.FromSessionID); err != nil {
		return nil, RoomPostOut{}, err
	}
	if err = s.refuseMentions(ctx, in.Room, in.Text, w.session); err != nil {
		return nil, RoomPostOut{}, err
	}
	err = s.checkRoomLimit(ctx, &w)
	if res, lim, ok := limitedResult(err); ok {
		return res, RoomPostOut{Room: in.Room, LimitedOut: lim}, nil
	}
	if err != nil {
		return nil, RoomPostOut{}, err
	}
	l, err := s.cfg.Rooms.Post(ctx, &room.PostInput{
		Room: in.Room, Text: in.Text, Kind: in.Kind, Author: w.label, AuthorSession: w.session, Machine: w.machine,
	})
	if err != nil {
		return nil, RoomPostOut{}, err
	}
	return nil, RoomPostOut{ID: l.ID.Hex(), Room: "#" + l.Room, At: l.CreatedAt.UTC().Format(time.RFC3339)}, nil
}

func (s *Server) roomRead(ctx context.Context, _ *mcp.CallToolRequest, in RoomReadIn) (*mcp.CallToolResult, RoomReadOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, RoomReadOut{}, err
	}
	session := ""
	if strings.TrimSpace(in.FromSessionID) != "" {
		w, err := s.roomWho(ctx, in.FromSessionID)
		if err != nil {
			return nil, RoomReadOut{}, err
		}
		session = w.session
	}
	lines, err := s.cfg.Rooms.Read(ctx, &room.ReadInput{Room: in.Room, Since: in.Since, Limit: in.Limit, Session: session})
	if err != nil {
		return nil, RoomReadOut{}, err
	}
	out := RoomReadOut{Room: "#" + strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(in.Room), "#")), Lines: make([]RoomLineView, 0, len(lines))}
	for i := range lines {
		l := &lines[i]
		out.Lines = append(out.Lines, RoomLineView{
			ID: l.ID.Hex(), At: l.CreatedAt.UTC().Format(time.RFC3339), Kind: string(l.Kind), Author: l.Author, Machine: l.Machine, Text: l.Text, Owner: l.FromOwner && !l.Others,
		})
	}
	if len(lines) > 0 {
		out.LastID = lines[len(lines)-1].ID.Hex()
	}
	return nil, out, nil
}

func (s *Server) roomUnread(ctx context.Context, _ *mcp.CallToolRequest, in RoomUnreadIn) (*mcp.CallToolResult, RoomUnreadOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, RoomUnreadOut{}, err
	}
	if strings.TrimSpace(in.FromSessionID) == "" {
		return nil, RoomUnreadOut{}, errx.Validation("from_session_id is required")
	}
	w, err := s.roomWho(ctx, in.FromSessionID)
	if err != nil {
		return nil, RoomUnreadOut{}, err
	}
	rows, err := s.cfg.Rooms.Unread(ctx, w.session)
	if err != nil {
		return nil, RoomUnreadOut{}, err
	}
	out := RoomUnreadOut{Rooms: make([]RoomUnreadView, 0, len(rows))}
	for _, r := range rows {
		out.Rooms = append(out.Rooms, RoomUnreadView{Room: "#" + r.Room, Unread: r.Count, LastAt: r.LastAt.UTC().Format(time.RFC3339)})
	}
	return nil, out, nil
}

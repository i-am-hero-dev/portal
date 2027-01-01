// Package mcpserver — tools_room_members.go: who listens to a room. Members
// are the open sessions that held a task of the project (or the task) or
// worked in its repo in the last 24 hours, plus the ones that joined. A
// member is told about a mention or a request by a short notification and
// reads the room itself.
package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// RoomJoinIn is the join_room and leave_room input.
type RoomJoinIn struct {
	Room          string `json:"room" jsonschema:"#PROJECT_KEY or #TASK_KEY"`
	FromSessionID string `json:"from_session_id" jsonschema:"your own session id"`
}

// RoomJoinOut confirms a join or a leave.
type RoomJoinOut struct {
	Room   string `json:"room"`
	Member bool   `json:"member" jsonschema:"true after join_room, false after leave_room"`
}

// RoomMembersIn is the room_members input.
type RoomMembersIn struct {
	Room string `json:"room" jsonschema:"#PROJECT_KEY or #TASK_KEY"`
}

// RoomMemberView is one member of a room.
type RoomMemberView struct {
	SessionID string   `json:"session_id" jsonschema:"mention it in a line as @<first 8 or more characters>"`
	Name      string   `json:"name,omitempty"`
	Machine   string   `json:"machine,omitempty"`
	Why       []string `json:"why" jsonschema:"held task, worked in repo, joined"`
	// HoldsTask is true when the session holds the room's task right now.
	HoldsTask bool `json:"holds_task,omitempty"`
}

// RoomMembersOut lists the members of a room.
type RoomMembersOut struct {
	Room    string           `json:"room"`
	Members []RoomMemberView `json:"members"`
}

func (s *Server) registerRoomMemberTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "join_room",
		Description: "Become a member of a room (#PROJECT_KEY or #TASK_KEY) your activity does not put you in. Members are told, with a short notification and without the text, when they are mentioned (@<session id>) or a request is posted in the room of a task they hold; read with room_read when you are free. " +
			"Example: {\"room\":\"#HERO\",\"from_session_id\":\"<your id>\"}.",
	}, s.joinRoom)
	addTool(s.mcp, &mcp.Tool{
		Name: "leave_room",
		Description: "Stop being a member of a room: no notifications from it and it is no longer listed by room_unread, also when your activity would keep you in. join_room undoes it. A session also leaves every room when it ends. " +
			"Example: {\"room\":\"#HERO\",\"from_session_id\":\"<your id>\"}.",
	}, s.leaveRoom)
	addTool(s.mcp, &mcp.Tool{
		Name: "room_members",
		Description: "List the open sessions that listen to a room: session id, name, machine and why (held task, worked in repo, joined). Project room members: sessions that in the last 24 hours held a task of the project or worked in its repo or folder, plus the ones that joined. " +
			"Task room members: the sessions that hold or are linked to the task, plus the ones that joined. Mention one in a line as @<first 8 or more characters of its session id>. Example: {\"room\":\"#HERO-478\"}.",
		Annotations: readOnly,
	}, s.roomMembers)
}

func (s *Server) joinRoom(ctx context.Context, _ *mcp.CallToolRequest, in RoomJoinIn) (*mcp.CallToolResult, RoomJoinOut, error) {
	return s.setRoomMember(ctx, in, true)
}

func (s *Server) leaveRoom(ctx context.Context, _ *mcp.CallToolRequest, in RoomJoinIn) (*mcp.CallToolResult, RoomJoinOut, error) {
	return s.setRoomMember(ctx, in, false)
}

func (s *Server) setRoomMember(ctx context.Context, in RoomJoinIn, join bool) (*mcp.CallToolResult, RoomJoinOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, RoomJoinOut{}, err
	}
	if strings.TrimSpace(in.FromSessionID) == "" {
		return nil, RoomJoinOut{}, errx.Validation("from_session_id is required")
	}
	w, err := s.roomWho(ctx, in.FromSessionID)
	if err != nil {
		return nil, RoomJoinOut{}, err
	}
	if join {
		if err = s.refuseJoin(ctx, in.Room, w.session); err != nil {
			return nil, RoomJoinOut{}, err
		}
		err = s.cfg.Rooms.Join(ctx, in.Room, w.session)
	} else {
		err = s.cfg.Rooms.Leave(ctx, in.Room, w.session)
	}
	if err != nil {
		return nil, RoomJoinOut{}, err
	}
	return nil, RoomJoinOut{Room: roomLabel(in.Room), Member: join}, nil
}

func (s *Server) roomMembers(ctx context.Context, _ *mcp.CallToolRequest, in RoomMembersIn) (*mcp.CallToolResult, RoomMembersOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, RoomMembersOut{}, err
	}
	members, err := s.cfg.Rooms.Members(ctx, in.Room)
	if err != nil {
		return nil, RoomMembersOut{}, err
	}
	out := RoomMembersOut{Room: roomLabel(in.Room), Members: make([]RoomMemberView, 0, len(members))}
	for i := range members {
		m := &members[i]
		why := make([]string, 0, len(m.Why))
		for _, w := range m.Why {
			why = append(why, string(w))
		}
		out.Members = append(out.Members, RoomMemberView{
			SessionID: m.Session, Name: m.Name, Machine: m.Machine, Why: why, HoldsTask: m.Holds,
		})
	}
	return nil, out, nil
}

// roomLabel shows a room name the way the tools do: "#KEY", upper case.
func roomLabel(name string) string {
	return "#" + strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(name), "#"))
}

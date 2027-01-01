package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What the tests in mcpserver_test reach of the server. They use the mocks of this
// package's interfaces, which a test in the package cannot import.

// Bare is a server over cfg alone: its handlers can be called, nothing is registered.
func Bare(cfg *Config) *Server { return &Server{cfg: *cfg} }

// SetReleases and SetOrchestrators set a part without registering its tools.
func (s *Server) SetReleases(r Releases) *Server           { s.releases = r; return s }
func (s *Server) SetOrchestrators(o Orchestrators) *Server { s.orchestrators = o; return s }

// SDK and HTTP are the server as a client of the library and of the route meets it.

// The hooks are set by mcpserver_test before any test runs.
var (
	// BuildFullServer makes a server with every tool registered, over mocks.
	BuildFullServer func(testing.TB) *Server
	// BuildTaskReader makes the reader that lets answer_reading be registered.
	BuildTaskReader func(testing.TB) TaskReader
	// BuildVaults makes the vaults whose tools are added after New.
	BuildVaults func(testing.TB) Vaults
)

// fullServer is a server with every tool registered; a call of a service fails the test.
func fullServer(t testing.TB) *Server {
	t.Helper()
	return BuildFullServer(t)
}

var (
	ProjectSettingsOf      = (*Server).projectSettings
	ProjectPaceOf          = (*Server).projectPace
	GetProject             = (*Server).getProject
	SecretTaint            = (*Server).secretTaint
	MarkBusy               = (*Server).markBusy
	InFlightViewOf         = inFlightView
	TaskTiersOf            = (*Server).taskTiers
	TiersOut               = tiersOut
	TierViewOf             = (*Server).tierView
	FilterTier             = (*Server).filterTier
	CommitsToApprove       = (*Server).commitsToApprove
	ReplyToOwner           = (*Server).replyToOwner
	RefuseRunToken         = refuseRunToken
	AddRepo                = (*Server).addRepo
	RemoveRepo             = (*Server).removeRepo
	AddDirectory           = (*Server).addDirectory
	RemoveDirectory        = (*Server).removeDirectory
	GetTask                = (*Server).getTask
	DispatchToSessions     = (*Server).dispatchToSessions
	ScheduleSessionMessage = (*Server).scheduleSessionMessage
	CancelScheduledMessage = (*Server).cancelScheduledMessage
	SetVerifyTemplate      = (*Server).setVerifyTemplate
	ValidAgentAccess       = validAgentAccess
	ValidTemplate          = validTemplate
	MyMessages             = (*Server).myMessages
	TaskTestsOf            = (*Server).taskTests
	CheckTested            = (*Server).checkTested
	SendSessionMessage     = (*Server).sendSessionMessage
	GetSessionMessage      = (*Server).getSessionMessage
	ListSessions           = (*Server).listSessions
	ClaimTask              = (*Server).claimTask
	ReleaseTask            = (*Server).releaseTask
	AsCreator              = (*Server).asCreator
	RequestWork            = (*Server).requestWork
	RefuseUnreached        = (*Server).refuseUnreached
	AskOwner               = (*Server).askOwner
	JoinRoom               = (*Server).joinRoom
	RoomPost               = (*Server).roomPost
	AssignTask             = (*Server).assignTask
	CheckRoleClose         = (*Server).checkRoleClose
	CheckRoleSession       = (*Server).checkRoleSession
	CheckRoleReviewer      = (*Server).checkRoleReviewer
	CheckRoleReceiver      = (*Server).checkRoleReceiver
)

// OrchestratorCtx is a call of the orchestrator run of HERO.
var OrchestratorCtx = orchestratorCtx

// HubOf, Told and AskHub drive a hub of one build; see tool_news_test.go.
var (
	HubOf     = hubOf
	NewLists  = newLists
	Told      = told
	AskHub    = askHub
	BothKinds = bothKinds
	ListTools = listTools
)

// ErrProjectsUnread is the refusal when the projects of a session cannot be read.
var ErrProjectsUnread = errProjectsUnread

// SendLimited is the refusal of send_session_message by a budget.
type SendLimited = sendLimitedError

// NewSendLimited makes the refusal that a test reads back from an error result.
func NewSendLimited(msg string, wait int) SendLimited { return SendLimited{msg: msg, wait: wait} }

// WireSend registers send_session_message alone, as the server does, for a caller.
func WireSend(srv *mcp.Server, s *Server, caller context.Context) {
	addTool(srv, &mcp.Tool{Name: "send_session_message"}, func(_ context.Context, req *mcp.CallToolRequest, in SendSessionMessageIn) (*mcp.CallToolResult, SendSessionMessageOut, error) {
		return s.sendSessionMessage(caller, req, in)
	})
}

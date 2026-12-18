package demo

// Every MongoDB collection of the app is listed in exactly one of the three
// tables below. TestEveryCollectionIsClassified scans the source for
// collection names and fails when a new one is missing, so a new
// tenant-scoped collection cannot silently survive the hourly reset (a
// visitor's data would then outlive the hour, or worse, mix into the seeded
// state).

// ownerField is the document field that ties a row to the demo account. All
// collections use "tenantID" except those listed here.
var ownerField = map[string]string{
	// The audit log records who acted (userID), not a tenant.
	"audit_logs": "userID",
}

// wiped are the collections emptied for the demo tenant on every reset.
// Rows of other tenants are never touched: every delete is filtered by the
// owner field.
var wiped = []string{
	// Work items and what hangs off them.
	"tasks", "task_counters", "task_comments", "task_description_history", "project_prd_versions",
	"task_deliveries", "task_comment_keys", "task_reminders", "task_tab_seen", "taskEmbeddings", "projects", "thoughts",
	"highlights", "perspectives", "tagHolds", "prd_review_budget",
	// Files. The bytes of attachments in R2 are deleted by the Resetter.
	"attachments", "attachmentUploadLinks", "attachmentDownloadLinks", "pages", "pageUploadLinks", "pageAnswers", "pageTakedowns", "pageLocks",
	// Agents, runners and runs. A demo account cannot create most of these
	// (plan "demo"), the rows are listed so nothing a bug let through stays.
	"agent_actions", "agent_events", "agent_sessions", "agent_session_tasks",
	"agent_transcripts", "agent_routes", "agent_messages", "room_lines", "room_reads", "room_members", "room_notices", "agent_runs", "agent_run_logs",
	"planning_runs", "planning_plans",
	"runners", "claude_limit_samples", "claude_limit_pushes", "run_secrets", "run_endpoints", "run_defaults", "verify_templates", "task_tier_user", "task_tier_projects", "task_tier_reads", "tier_predictions",
	// Credentials and outside connections: always empty for the demo, and
	// must stay empty.
	"api_tokens", "oauthCodes", "push_subscriptions", "webhook_subscriptions",
	"inbound_hooks", "vaults", "github_app_installations", "contexts",
	// Assistant chat and feedback the visitors typed.
	"assistantSessions", "assistantMessages", "feedback", "feedbackImages",
	// What the demo account did.
	"audit_logs",
}

// kept are tenant-scoped collections that the reset does not empty, with the
// reason. They are rewritten or left in place on purpose.
var kept = map[string]string{
	"users":          "the demo user keeps its id; the seed upserts the record",
	"tenants":        "the demo user's personal tenant record is made by a migration and stays; the reset never touches it",
	"tenant_members": "the demo user's owner membership stays with its tenant record",
	"subscriptions":  "the seed upserts the record and sets plan=demo",
	"user_sessions":  "demo sessions survive a reset: a visitor keeps their cookie and lands on the fresh data (they expire on their own after demomode.SessionLifetime)",
}

// global are collections with no tenant: nothing of the demo account lives
// in them, so the reset leaves them alone.
var global = map[string]string{
	"migrations":   "migration bookkeeping",
	"oauthClients": "dynamic client registration happens before anyone signs in; no tenantID",
	"pageBlobs":    "page bytes keyed by storage key, no tenantID; a demo account has no token, so it cannot publish a page",
}

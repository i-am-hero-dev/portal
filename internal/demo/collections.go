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
	"session_dispatches",
	// Work items and what hangs off them.
	"review_findings", "tasks", "task_counters", "task_comments", "task_description_history", "project_prd_versions",
	"task_deliveries", "mergeclose_found", "task_comment_keys", "task_reactions", "task_reminders", "task_tab_seen", "taskEmbeddings", "searchSemantic", "projects", "thoughts",
	"highlights", "perspectives", "tagHolds", "prd_review_budget",
	// Files. The bytes of attachments in R2 are deleted by the Resetter.
	"attachments", "attachmentUploadLinks", "attachmentDownloadLinks", "repoFiles", "repoFileBlobs", "pages", "pageUploadLinks", "pageAnswers", "pageFields", "pageTakedowns", "pageLocks",
	// Agents, runners and runs. A demo account cannot create most of these
	// (plan "demo"), the rows are listed so nothing a bug let through stays.
	"agent_actions", "agent_events", "agent_sessions", "agent_session_tasks", "agent_stalls",
	"agent_transcripts", "agent_transcript_uploads", "agent_routes", "agent_project_sessions", "agent_session_activity", "agent_messages", "room_lines", "room_reads", "room_members", "room_notices", "wal_entries", "epic_qa_pending", "agent_runs", "agent_run_logs", "merge_resolutions", "rules_checks", "test_jobs", "test_plans", "runner_session_events", "runner_session_weeks", "spend_hours", "spend_estimates", "project_pace",
	"planning_runs", "planning_plans",
	"runners", "claude_limit_samples", "claude_limit_pushes", "run_secrets", "run_endpoints", "run_defaults", "verify_templates", "task_tier_user", "task_tier_projects", "task_tier_reads", "repo_pr_policies", "repair_lanes", "epic_qa_rounds", "tier_predictions", "release_lines", "release_marks", "release_steps", "orchestrator_settings", "orchestrator_runs", "orchestrator_asks", "security_scans", "security_findings", "security_reads",
	// Credentials and outside connections: always empty for the demo, and
	// must stay empty.
	"api_tokens", "oauthCodes", "push_subscriptions", "webhook_subscriptions", "webhook_bodies",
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
	"tenant_invites": "always empty for the demo: the demo wall blocks the page that makes them",
	"subscriptions":  "the seed upserts the record and sets plan=demo",
	"user_sessions":  "demo sessions survive a reset: a visitor keeps their cookie and lands on the fresh data (they expire on their own after demomode.SessionLifetime)",
}

// global are collections with no tenant: nothing of the demo account lives
// in them, so the reset leaves them alone.
var global = map[string]string{
	"spend_marks":              "how far the waiter summed spend by hour, for the whole installation, no tenantID",
	"admin_health":             "one installation-wide Temporal health sample, no tenantID",
	"migrations":               "migration bookkeeping",
	"oauthClients":             "dynamic client registration happens before anyone signs in; no tenantID",
	"pageBlobs":                "page bytes keyed by storage key, no tenantID; a demo account has no token, so it cannot publish a page",
	"question_triage_spend":    "one installation-wide sum of money per day, no tenantID",
	"runner_release_manifests": "global release metadata refreshed by the waiter",
	"platform_skills":          "shared interview instructions refreshed by the waiter",
}

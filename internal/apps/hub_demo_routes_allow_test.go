package apps

// demoAllowed lists every mutating route (POST, PUT, PATCH, DELETE) that is
// deliberately open to the shared demo session. A route is either
// blocked by demomode.Restricted or listed here; hub_demo_routes_test.go
// fails on a route that is neither, so a new route is a conscious decision:
// add it here (it may be used from the demo) or add its prefix to
// pkg/demomode/restrict.go (it may not).
//
// Keys are "METHOD pattern" exactly as the router prints them.

// demoAllowedOwnData: the route only reads or writes the signed-in tenant's
// own tasks, projects, inbox or UI settings. For the demo that is the shared
// demo tenant, which the hourly reset restores; plan limits cap volume.
var demoAllowedOwnData = map[string]bool{
	"DELETE /api/projects/:id":                           true,
	"DELETE /api/v1/inbox/:id":                           true,
	"DELETE /api/v1/perspectives/:id":                    true,
	"DELETE /api/v1/tasks/:id":                           true,
	"DELETE /api/v1/tasks/:id/claim":                     true,
	"DELETE /api/v1/tasks/:id/tags/*":                    true,
	"DELETE /attachments/:id":                            true,
	"DELETE /inbox/:id":                                  true,
	"DELETE /perspectives/:id":                           true,
	"DELETE /projects/:id":                               true,
	"DELETE /projects/:id/agent-routes/:rid":             true,
	"DELETE /tasks/:id":                                  true,
	"DELETE /tasks/:id/comments/:commentID":              true,
	"DELETE /tasks/:id/gtd/deps/:depID":                  true,
	"DELETE /tasks/:id/tags/*":                           true,
	"DELETE /tasks/:id/highlights/:hid":                  true,
	"DELETE /tasks/:id/links/:index":                     true,
	"DELETE /tasks/:id/references":                       true,
	"DELETE /tasks/:id/scenarios/:sid":                   true,
	"DELETE /tasks/:id/source":                           true,
	"POST /api/projects":                                 true,
	"POST /api/projects/:id/reviewed":                    true,
	"POST /api/v1/agent/stale/:taskId/snooze":            true,
	"POST /api/v1/deploys":                               true,
	"POST /api/v1/inbox":                                 true,
	"POST /api/v1/inbox/:id/process":                     true,
	"POST /api/v1/perspectives":                          true,
	"POST /api/v1/tags/hold":                             true,
	"POST /api/v1/tasks":                                 true,
	"POST /api/v1/tasks/:id/claim":                       true,
	"POST /api/v1/tasks/:id/comments":                    true,
	"POST /api/v1/tasks/:id/merge":                       true,
	"POST /api/v1/tasks/:id/tags":                        true,
	"POST /areas/rename":                                 true,
	"POST /auth/logout":                                  true,
	"POST /contexts/hold":                                true,
	"POST /contexts/describe":                            true, // the demo user's own contexts
	"POST /contexts/merge":                               true,
	"POST /contexts/delete":                              true,
	"POST /feedback":                                     true,
	"POST /inbox":                                        true,
	"POST /inbox/:id/process":                            true,
	"POST /inbox/:id/add-to":                             true,
	"POST /perspectives":                                 true,
	"POST /projects":                                     true,
	"POST /projects/:id/agent-routes":                    true,
	"POST /projects/:id/attachments":                     true,
	"POST /projects/:id/settings/workflow/add-status":    true,
	"POST /projects/:id/settings/workflow/remove-status": true,
	"POST /projects/:id/settings/workflow/reset":         true,
	"POST /projects/:id/tiers":                           true,
	"POST /projects/:id/tiers/check":                     true, // parses the text, stores nothing
	"POST /projects/:id/tiers/clear":                     true,
	"POST /projects/:id/tiers/copy":                      true,
	"POST /projects/:id/tiers/gates/off":                 true,
	"POST /projects/:id/tiers/gates/on":                  true,
	"POST /review/:id":                                   true,
	"POST /review/check/:id/back":                        true,
	"POST /review/someday/:id/drop":                      true,
	"POST /review/someday/:id/promote":                   true,
	"POST /settings/feedback/:id/reply":                  true,
	"POST /settings/focus":                               true,
	"POST /settings/theme":                               true,
	"POST /settings/tiers":                               true,
	"POST /settings/tiers/check":                         true, // parses the text, stores nothing
	"POST /settings/tiers/reset":                         true,
	"POST /tasks":                                        true,
	"POST /tasks/:id/assistant":                          true,
	"POST /tasks/:id/attachments":                        true,
	"POST /tasks/:id/tier":                               true,
	"POST /tasks/:id/checkoff":                           true,
	"POST /tasks/:id/close-direct":                       true,
	"POST /tasks/:id/comments":                           true,
	"POST /tasks/:id/flag":                               true,
	"POST /tasks/:id/gtd/deps":                           true,
	"POST /tasks/:id/gtd/repeat":                         true,
	"POST /tasks/:id/gtd/schedule":                       true,
	"POST /tasks/:id/tags":                               true,
	"POST /tasks/:id/highlights":                         true,
	"POST /tasks/:id/links":                              true,
	"POST /tasks/:id/parent":                             true,
	"POST /tasks/:id/links/:index/confirm":               true,
	"POST /tasks/:id/references":                         true,
	"POST /tasks/:id/scenarios":                          true,
	"POST /tasks/:id/scenarios/:sid":                     true,
	"POST /tasks/:id/scenarios/:sid/verdict":             true,
	"POST /tasks/:id/questions/:qid/answer":              true,
	"POST /tasks/:id/sheet/release":                      true,
	"POST /tasks/:id/source":                             true,
	"POST /tenants/switch":                               true, // the demo user has one tenant: any other is refused
	"POST /t/:key/open":                                  true, // the chooser of a key in several tenants: same membership check as the switch
	"POST /tasks/:id/subtasks":                           true,
	"PUT /api/projects/:id":                              true,
	"PUT /api/v1/tasks/:id":                              true,
	"PUT /api/v1/tasks/:id/reorder":                      true,
	"PUT /inbox/:id":                                     true,
	"PUT /projects/:id":                                  true,
	"PUT /projects/:id/goals":                            true,
	"POST /projects/:id/goals/draft/accept":              true,
	"POST /projects/:id/goals/draft/reject":              true,
	"POST /projects/:id/goals/chat":                      true,
	"PUT /projects/:id/settings/workflow":                true,
	"PUT /tasks/:id":                                     true,
	"PUT /tasks/:id/assignee":                            true,
	"PUT /tasks/:id/inline/desc":                         true,
	"PUT /tasks/:id/inline/priority":                     true,
	"PUT /tasks/:id/inline/status":                       true,
	"PUT /tasks/:id/inline/title":                        true,
	"PUT /tasks/:id/inline/type":                         true,
	"PUT /tasks/:id/reorder":                             true,
}

// demoAllowedNotSession: the route cannot be used with a demo session at
// all: it is public (sign-in, the demo entry), authenticated by a bearer
// token, a runner secret, a signed webhook or an upload token, and the demo
// plan has no tokens or runners.
var demoAllowedNotSession = map[string]bool{
	"POST /api/hooklogin/start":              true,
	"POST /api/v1/agent-messages/reply":      true,
	"POST /api/v1/agent-messages/lease":      true,
	"POST /api/v1/agent-messages/settle":     true,
	"POST /api/v1/agent-messages/seen":       true,
	"POST /api/hooklogin/poll":               true,
	"POST /api/runner/pair":                  true,
	"POST /api/runner/pair/poll":             true,
	"POST /api/runner/v1/hello":              true,
	"POST /api/runner/v1/lease":              true,
	"POST /api/runner/v1/repo-access":        true,
	"POST /api/runner/v1/verify-templates":   true,
	"POST /api/v1/agent-events":              true,
	"POST /api/v1/agent-sessions/transcript": true,
	"POST /api/v1/github/webhook":            true,
	"POST /auth/:provider/callback":          true,
	"POST /auth/dev-login":                   true,
	"POST /auth/magic-link":                  true,
	"POST /auth/magic-link/verify":           true,
	"POST /demo":                             true,
	"POST /hooks/in/:token":                  true,
	"POST /oauth/register":                   true,
	"POST /oauth/token":                      true,
	"POST /uploads/:token":                   true,
}

// demoAllowedWhenPlanning are the plan-review routes: the hub registers them
// only when an LLM key turns planning on, so the test sees them in one
// environment and not in another. They are the demo user's own data (its
// tasks' plans) and allowed; a missing one is not a stale entry.
var demoAllowedWhenPlanning = map[string]bool{
	"DELETE /api/v1/tasks/:id/plan/subtasks/:order":  true,
	"DELETE /tasks/:id/plan/:planID/subtasks/:order": true,
	"PATCH /api/v1/tasks/:id/plan/subtasks/:order":   true,
	"PATCH /tasks/:id/plan/:planID/subtasks/:order":  true,
	"POST /api/v1/tasks/:id/plan":                    true,
	"POST /api/v1/tasks/:id/plan/approve":            true,
	"POST /api/v1/tasks/:id/plan/reject":             true,
	"POST /api/v1/tasks/:id/plan/subtasks":           true,
	"POST /tasks/:id/plan":                           true,
	"POST /tasks/:id/plan/:planID/approve":           true,
	"POST /tasks/:id/plan/:planID/reject":            true,
	"POST /tasks/:id/plan/:planID/subtasks":          true,
}

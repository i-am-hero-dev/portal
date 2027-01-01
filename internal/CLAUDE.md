# internal/ — Go and views rules (auto-loaded when working under internal/)

Conventions for Go code and templ views in this repo. Domain-specific rules live in `internal/<domain>/CLAUDE.md`.

## Go conventions: architecture detail, code documentation, testing


### Architecture Conventions

- **Layered architecture:** handler → service → storage (never skip layers)
- **Domain packages:** `internal/<domain>/` with `iface.go`, `model/`, `service/`, `storage/`, `handlers/`, `views/`
- **MongoDB driver v2:** `go.mongodb.org/mongo-driver/v2` — use `bson.ObjectID`, `bson.D`, NOT v1 primitives
- **BSON tags:** `camelCase` (e.g. `objectResource`, `userID`, `createdAt`)
- **Error handling:** `errx` package for domain errors, `fmt.Errorf("context: %w", err)` wrapping
- **Timestamps:** `utc.Now()` — never `time.Now()` (including in tests)
- **Logging:** `zap.Logger` with typed fields only, never `fmt.Printf` or `log.Println`
- **DI:** Config struct + `Validate()` + functional Options pattern
- **Indexes:** `mg.EnsureIndexes()` helper, not raw `Indexes().CreateMany()`
- **Storage stores** `*mongo.Collection` directly (not `*mg.Session` + collName)
- **Tenant isolation:** `tenantID` field on documents, middleware auto-injection
- **File size limit:** max 255 lines per `.go` file, tests too — split into focused files if exceeded. `internal/codelimits/long_files.txt` names the old test files that are longer; it only shrinks. `make test-changed` checks this, new task keys in comments and the skill rule below
- **Handlers accept interfaces**, not concrete types — `Accept interfaces, return structs`
- **JSON responses:** typed response structs only — never `fiber.Map` for API responses
- **Validation errors:** use `errx.Validation()`, never bare `fmt.Errorf` for input validation
- **Interfaces include lifecycle:** if a type has `Close()`, the interface must declare it too


### Code Documentation Guidelines

All code must be thoroughly documented. Every piece of code should explain **why** it exists and **what problem** it solves.

- **Package comments:** explain the package's purpose and responsibility
- **Exported functions/methods:** document what they do, why they exist, and any non-obvious behavior
- **Structs and fields:** explain the purpose of each struct and its fields, especially when the name alone is not sufficient
- **Internal logic:** add inline comments for non-trivial logic — explain *why* the code does something, not *what* it does (the code shows what)
- **Patterns and trade-offs:** when using a specific pattern (e.g. `var _ Interface = (*Impl)(nil)` for compile-time checks, `SetTimeFn` for test injection), explain why this approach was chosen
- **Domain context:** explain domain-specific terms, business rules, and constraints embedded in code
- **Edge cases:** document why specific checks, guards, or fallbacks exist
- **No task keys in code comments.** Don't write `PROJ-340` (or "see PROJ-319") in `.go`, `.templ`, JS, CSS or test comments. The comment explains the *why* in plain words, so it reads on its own. The task key goes in the commit message (`fix(auth): PROJ-325 …`), and `git log --follow` / `git blame` lead from the line to the task. Why: the code is published to the open-source repo i-am-hero-dev/portal, where a key means nothing. Comments can't be stripped at export either: the public tree must stay byte-identical so imported pull requests apply. Existing keys stay until their file is touched anyway; then reword that comment.


### Testing Guidelines

- `testify` (`require`, `assert`) for assertions, `mockery` for mocks
- Errors always checked with `require.NoError(t, err)` — never ignored
- Storage tests: integration only (`dockertest`), no mocks — real DB
- Only `*/storage` packages use a real database. Everything else (services, handlers, activities, `cmd`) runs on mocks made by mockery (`.mockery.yaml`): no `dockermongo`, no container, no hand-written type in place of a storage. The old test files that still do are in `internal/codelimits/server_tests.txt` and `storage_fakes.txt`, each with its count; both lists only shrink, and `make test-changed` checks them
- Table-driven tests preferred, test helpers use `t.Helper()`
- Requests to a Fiber app: `app.Test(req, dockertool.RequestLimit)`, never `app.Test(req)`: its 1 s default fails on a busy machine
- Test names describe scenario: `TestService_Create_ValidatesRequired`

## Go runtime rules: resource lifecycle, Temporal activities, error handling


### Resource Lifecycle Rules

- **Every opened resource must have a shutdown hook** — Redis client, MongoDB session, Temporal client, event subscribers all need `Close()`/`Disconnect()` on shutdown
- **Shutdown hooks must have timeouts** — use `context.WithTimeout`, never `context.Background()` in shutdown paths
- **Fatal startup errors must `os.Exit(1)`** — never use bare `return` in `main()` for fatal errors (exit code 0 = success, process managers won't restart)
- **Logger must be environment-aware** — `zap.NewProduction()` in production, `zap.NewDevelopment()` in dev. Build logger after config is loaded

### Temporal workflows that run during a deploy

- **A changed order of steps goes behind `workflow.GetVersion`**; the old branch stays for the workflows that run. `TestReplay_*` in `cmd/waiter` replays stored histories and fails otherwise; a new workflow needs a recorded history (`make record-histories`). How: skill `temporal`, "Changing a workflow that may be running".

### Temporal Activity Rules

- **Use `mg.WithTenant()` (not `MustWithTenant`) in storage called from activities** — activities have no HTTP session, `MustWithTenant` panics crash the worker
- **Activities must be idempotent** — use delete-before-insert or MERGE patterns
- **Never compute the same data twice in one workflow** — pass results between activities via workflow I/O, or combine compute+save into a single activity
- **Validate all inputs from external sources** — webhook payloads, event data are user-influenced even if authenticated

### Error Handling Rules (expanded)

- **Never discard errors with `_`** — if an error is truly ignorable, log it at `zap.Debug` level with context
- **Never log success unconditionally after fallible operations** — success logs must be inside the success branch
- **Maps accessed from multiple goroutines need `sync.RWMutex`** — or document that concurrent access is impossible
- **`Find*` methods must return sentinel errors on not-found** — never return `(nil, nil)`, use `errx.NotFound()`


## Views: Templ and escaping (XSS)


### Templ Guidelines

- **Go structs in `.go` files, not `.templ` files:** Template data structs (request/response types, view models) must live in a separate `.go` file (e.g. `response.go`) in the same package, not inside `.templ` files. Templ files should only contain `templ` components.
- Always run `templ generate` after modifying `.templ` files; commit generated `_templ.go` files
- **`hx-boost="false"` on external/redirect links:** The app uses `hx-boost="true"` on `<body>`. Links that navigate to external sites or trigger server-side redirects to external URLs (OAuth login) must have `hx-boost="false"` — otherwise htmx intercepts them as AJAX and the cross-origin redirect fails silently

#### Views: escaping rules (XSS)

Task titles, descriptions, comments, feedback and inbox items are written by agents through MCP/API — treat all of it as untrusted.

- **Never build HTML with `fmt.Sprintf`, string concatenation or `strings.Builder`.** Render a templ component (templ escapes). If a Go-built error page is unavoidable, wrap every value in `html.EscapeString` (see `internal/apps/hub_handlers.go`).
- **`templ.Raw` only takes output of `pkg/markdown.RenderToHTML`.** Never pass raw task/comment/chat/feedback/inbox text to it.
- **`pkg/markdown` stays safe:** goldmark without `html.WithUnsafe`, `IsDangerousURL` in the link renderer, and no regex post-processing over rendered HTML (it breaks attributes).
- **Anything the client puts into `innerHTML`** (streamed assistant replies, HX fragments) is sanitized markdown HTML; fallbacks send `html.EscapeString(text)` or nothing — never the raw text.
- **`templ.SafeURL` only for paths starting with a literal `/`,** or after an explicit scheme check at render time (`httpsURL` in `internal/task/views`). Stored user URLs are re-checked even if validated on write. External links get `rel="noopener noreferrer"` and `hx-boost="false"`.
- **No inline `<script>`, `on*` attributes, `hx-on` or `hx-trigger` `[filter]` expressions at all** — the hub's CSP is `script-src 'self'` and htmx runs with `allowEval:false`. Behaviour goes into `static/js/handlers.js` (delegated, keyed by `data-*`); `TestTemplates_NoInlineScriptCode` enforces it.
- **No data inside inline `<script>`, `onclick` or `hx-on` strings.** Pass it through `data-*` attributes or `hx-vals` built with `json.Marshal`.
- **Parse ids before putting them in URLs or `HX-Redirect`** (`bson.ObjectIDFromHex`, key regexp); `url.QueryEscape` for query values, `url.PathEscape` for non-hex path segments.
- **A new view that shows agent-written text gets a payload test:** `<img src=x onerror=alert(1)>`, `<script>`, `[x](javascript:alert(1))` must not come out as live markup (see `pkg/markdown/render_test.go`).


#### UI rules — one place

- **All iamhero UI rules live in the `ui-review` skill** (`.claude/skills/ui-review/SKILL.md`): look and colours, empty states, live cards, errors in forms, phone, htmx traps, the review checklist. Load it when writing or changing UI (`.templ`, `terminal.css`, `static/js/app.js`) and run it before UI work is called done; a UI review subagent gets that path in its prompt. The approved look is `docs/mockups/terminal.html`. When the owner catches a new UI mistake, add it to the skill as a numbered rule with the task key. The escaping rules above stay here: they are security rules for any code that renders text.


## What a feature needs besides code


#### Help sheet for every feature

- **Every new feature, and every feature we work on, gets a help sheet:** a `?` button next to it that opens a dialog (`components.HelpButton` + `components.HelpSheet`) saying in plain words what each control does, what happens after the click, and what it does not do. The owner cannot keep up with how much the product does, so a label and a hover title are not enough. A feature is not done without its help sheet, and the sheet is updated in the same commit as the behaviour.

#### Agent skill for every agent-facing feature

- **A change to what agents can do through iamhero (an MCP tool or field, message delivery, limits, the hook) updates the plugin skill `plugin/plugins/iamhero/skills/iamhero-work/SKILL.md` in the same commit,** next to `internal/mcpserver/guide.md`. The skill is what agents in every session actually read; a tool missing from it goes unused. The skill is published to the public marketplace repo by `make deploy` (leak-checked). After a change of a tool run `make tool-list` and commit `internal/mcpserver/testdata/tools`: it is what agents see. When that changed and they need not know, a commit of the branch says why on a line of its own: `Skill-Unchanged: <reason>`.



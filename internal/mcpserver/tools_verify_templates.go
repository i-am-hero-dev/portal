// Package mcpserver — tools_verify_templates.go: the owner reads and edits
// the verify templates runners check agent work with (HERO-285).
package mcpserver

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// VerifyTemplateStore keeps the tenant's own verify templates.
type VerifyTemplateStore interface {
	List(ctx context.Context, project string) ([]proto.VerifyTemplate, error)
	Put(ctx context.Context, project string, t *proto.VerifyTemplate) (int, error)
	Delete(ctx context.Context, project, name string) error
}

var templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

const (
	maxTemplateCommands = 20
	maxTemplateText     = 2000
)

// VerifyTemplatesOut lists the templates.
type VerifyTemplatesOut struct {
	Templates []proto.VerifyTemplate `json:"templates"`
}

// SetVerifyTemplateIn is the set_verify_template input.
type SetVerifyTemplateIn struct {
	Name     string   `json:"name" jsonschema:"template name, lowercase letters, digits and dashes, e.g. go or jira-sync"`
	Image    string   `json:"image" jsonschema:"container image the commands run in, e.g. iamhero/verify-go:3"`
	Commands []string `json:"commands" jsonschema:"shell commands run in the repo folder, in order; 1 to 20"`
	// ProjectKey makes it a project template (HERO-286); empty = private.
	ProjectKey string   `json:"project_key,omitempty" jsonschema:"save it for this project's tasks only (wins over your private and the shared one of the same name); omit for your private template"`
	Secrets    []string `json:"secrets,omitempty" jsonschema:"run secret names the agent of a run with this template gets as environment variables, e.g. JIRA_TOKEN (values stay in the project's Run secrets)"`
	Hosts      []string `json:"hosts,omitempty" jsonschema:"hosts the agent may reach besides the model and iamhero: host, *.domain, optional :port, e.g. *.atlassian.net"`
}

// SetVerifyTemplateOut is the saved template's version.
type SetVerifyTemplateOut struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
}

// NameIn names a template.
type NameIn struct {
	Name       string `json:"name" jsonschema:"template name"`
	ProjectKey string `json:"project_key,omitempty" jsonschema:"remove the project template; omit for your private one"`
}

// ListTemplatesIn is the list_verify_templates input.
type ListTemplatesIn struct {
	ProjectKey string `json:"project_key,omitempty" jsonschema:"list what a task of this project gets (with its project templates); omit for shared and private only"`
}

func (s *Server) addVerifyTemplateTools() {
	if s.cfg.VerifyTemplates == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "list_verify_templates", Description: "List the verify templates your runners check agent work with (level shared = iamhero's, private = yours, project = one project's; same name: project over private over shared; with versions). Example: {} or {\"project_key\":\"HERO\"}."}, s.listVerifyTemplates)
	addTool(s.mcp, &mcp.Tool{Name: "set_verify_template", Description: "Owner tokens only: save a verify template (a new version; runners pick it up on their next run). A name a shared one has replaces it for you; with project_key it is for that project's tasks only. Example: {\"name\":\"go\",\"image\":\"iamhero/verify-go:3\",\"commands\":[\"go build ./...\",\"go test -short ./...\"]}."}, s.setVerifyTemplate)
	addTool(s.mcp, &mcp.Tool{Name: "remove_verify_template", Description: "Owner tokens only: remove your private (or, with project_key, a project) verify template; the next level of that name is used again. Example: {\"name\":\"go\"}."}, s.removeVerifyTemplate)
}

func (s *Server) listVerifyTemplates(ctx context.Context, _ *mcp.CallToolRequest, in ListTemplatesIn) (*mcp.CallToolResult, VerifyTemplatesOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	project, err := s.templateProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	list, err := s.cfg.VerifyTemplates.List(ctx, project)
	if err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	return nil, VerifyTemplatesOut{Templates: list}, nil
}

func (s *Server) setVerifyTemplate(ctx context.Context, _ *mcp.CallToolRequest, in SetVerifyTemplateIn) (*mcp.CallToolResult, SetVerifyTemplateOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, SetVerifyTemplateOut{}, err
	}
	if err := requireOwnerTokenFor(ctx, "change verify templates"); err != nil {
		return nil, SetVerifyTemplateOut{}, err
	}
	if err := validTemplate(&in); err != nil {
		return nil, SetVerifyTemplateOut{}, err
	}
	project, err := s.templateProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, SetVerifyTemplateOut{}, err
	}
	v, err := s.cfg.VerifyTemplates.Put(ctx, project, &proto.VerifyTemplate{Name: in.Name, Image: in.Image, Commands: in.Commands, Secrets: in.Secrets, Hosts: in.Hosts})
	if err != nil {
		return nil, SetVerifyTemplateOut{}, err
	}
	return nil, SetVerifyTemplateOut{Name: in.Name, Version: v}, nil
}

func (s *Server) removeVerifyTemplate(ctx context.Context, _ *mcp.CallToolRequest, in NameIn) (*mcp.CallToolResult, VerifyTemplatesOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	if err := requireOwnerTokenFor(ctx, "change verify templates"); err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	if !templateName.MatchString(in.Name) {
		return nil, VerifyTemplatesOut{}, errx.Validation("name: lowercase letters, digits and dashes, up to 40")
	}
	project, err := s.templateProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	if err := s.cfg.VerifyTemplates.Delete(ctx, project, in.Name); err != nil {
		return nil, VerifyTemplatesOut{}, err
	}
	return s.listVerifyTemplates(ctx, nil, ListTemplatesIn{ProjectKey: project})
}

func validTemplate(in *SetVerifyTemplateIn) error {
	if !templateName.MatchString(in.Name) || in.Name == "none" {
		return errx.Validation("name: lowercase letters, digits and dashes, up to 40 (not \"none\": verify.template: none switches verify off)")
	}
	// An image reference starts with a letter or digit, so it can never be
	// read as an option by the container CLI (HERO-327).
	if len(in.Image) > 200 || !imageRe.MatchString(in.Image) {
		return errx.Validation("image: required, a container image reference such as golang:1.26, up to 200 characters")
	}
	// A work template (secrets or hosts for the agent, HERO-286) may check
	// nothing; a pure verify template needs at least one command.
	if len(in.Commands) > maxTemplateCommands || (len(in.Commands) == 0 && len(in.Secrets) == 0 && len(in.Hosts) == 0) {
		return errx.Validation("commands: 1 to 20 (0 only for a template with secrets or hosts)")
	}
	for _, c := range in.Commands {
		if c == "" || utf8.RuneCountInString(c) > maxTemplateText {
			return errx.Validation("each command: 1 to 2000 characters")
		}
	}
	return validAgentAccess(in.Secrets, in.Hosts)
}

var (
	secretNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	// hostRe: a host name or a *.domain wildcard, optional :port; no
	// scheme, path or bare "*" (the allow-list would then mean anything).
	imageRe = regexp.MustCompile(`^[a-z0-9][a-zA-Z0-9._:/@+-]*$`)
	hostRe  = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]{0,62}\.)+[a-z]{2,63}(:[0-9]{1,5})?$`)
)

const maxAgentAccess = 10

// validAgentAccess checks a template's secret names and hosts.
func validAgentAccess(secrets, hosts []string) error {
	if len(secrets) > maxAgentAccess || len(hosts) > maxAgentAccess {
		return errx.Validation("secrets and hosts: up to 10 each")
	}
	for _, n := range secrets {
		if !secretNameRe.MatchString(n) {
			return errx.Validation("secret " + n + ": a run secret name, upper case, e.g. JIRA_TOKEN")
		}
	}
	for _, h := range hosts {
		if !hostRe.MatchString(h) {
			return errx.Validation("host " + h + ": a host name or *.domain, optional :port, e.g. *.atlassian.net")
		}
		if internalHost(h) {
			return errx.Validation("host " + h + ": local and internal names are not allowed")
		}
	}
	return nil
}

// templateProject resolves a project_key of the template tools to the
// project's own key ("" stays the private level); an unknown key is 404.
func (s *Server) templateProject(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return "", err
	}
	p := idx.byKey(key)
	if p == nil {
		return "", errx.NotFound("project not found: " + key)
	}
	return p.Key, nil
}

// internalHost reports a name that resolves inside a private network
// (.local, .localhost, .internal, cloud metadata): an allow-listed host the
// agent could use to reach services behind the owner's machine (HERO-327).
func internalHost(h string) bool {
	h = strings.TrimPrefix(h, "*.")
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

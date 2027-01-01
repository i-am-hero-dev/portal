// Package mcpserver — guide.go serves the agent cookbook (guide.md): call
// examples for every tool and the usual workflow. Agents get it three ways:
// a pointer in the server instructions, the "guide" tool (by topic) and the
// iamhero://guide resource, because MCP clients differ in what they read.
package mcpserver

import (
	"context"
	_ "embed"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/pkg/errx"
)

//go:embed guide.md
var guideText string

// GuideText is the whole agent guide, for the public /llm.md page which
// serves the same text so the two cannot drift apart.
func GuideText() string { return guideText }

// guideTopics splits guide.md on "## <topic>" headings.
func guideTopics() map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split("\n"+guideText, "\n## ")[1:] {
		name, body, _ := strings.Cut(part, "\n")
		out[strings.TrimSpace(name)] = "## " + name + "\n" + strings.TrimRight(body, "\n") + "\n"
	}
	return out
}

// topicNames lists the topics in a stable order for the tool description.
func topicNames() []string {
	names := make([]string, 0, len(guideTopics()))
	for n := range guideTopics() {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// GuideIn selects a topic; empty returns the whole guide.
type GuideIn struct {
	Topic string `json:"topic,omitempty" jsonschema:"one topic, e.g. workflow or reports; omit for the whole guide"`
}

// GuideOut is the guide text (markdown).
type GuideOut struct {
	Guide  string   `json:"guide"`
	Topics []string `json:"topics"`
}

const guideURI = "iamhero://guide"

func (s *Server) registerGuide() {
	addTool(s.mcp, &mcp.Tool{
		Name: toolGuide,
		Description: "How to use iamhero: the agent workflow and a call example for every tool. " +
			"Read it before your first change. Topics: " + strings.Join(topicNames(), ", ") + ".",
		Annotations: readOnly,
	}, s.guide)
	s.mcp.AddResource(&mcp.Resource{
		URI: guideURI, Name: toolGuide, MIMEType: "text/markdown",
		Description: "iamhero agent guide: workflow and call examples for every tool",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: guideURI, MIMEType: "text/markdown", Text: guideText}}}, nil
	})
}

func (s *Server) guide(_ context.Context, _ *mcp.CallToolRequest, in GuideIn) (*mcp.CallToolResult, GuideOut, error) {
	out := GuideOut{Guide: guideText, Topics: topicNames()}
	if t := strings.ToLower(strings.TrimSpace(in.Topic)); t != "" {
		text, ok := guideTopics()[t]
		if !ok {
			return nil, GuideOut{}, errx.Validation("unknown topic " + t + "; topics: " + strings.Join(out.Topics, ", "))
		}
		out.Guide = text
	}
	return nil, out, nil
}

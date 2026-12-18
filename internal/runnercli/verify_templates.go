package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"iamhero.dev/internal/runner/proto"
)

// templateSet is the verify templates a run uses (HERO-285 step 2): from
// the hub when it answers, else the copy cached at the last good fetch,
// else the built-ins compiled into this runner. Origin says which, so the
// run log can tell a stale copy from a fresh one.
type templateSet struct {
	List   []proto.VerifyTemplate
	Origin string // hub, cache or built-in
}

func (t templateSet) find(name string) (proto.VerifyTemplate, bool) {
	for i := range t.List {
		if t.List[i].Name == name {
			return t.List[i], true
		}
	}
	return proto.VerifyTemplate{}, false
}

// builtinSet is the last fallback.
func builtinSet() templateSet {
	return templateSet{List: proto.BuiltinVerifyTemplates(), Origin: "built-in"}
}

// templateFetcher is the part of the hub client loadTemplates needs.
type templateFetcher interface {
	VerifyTemplates(ctx context.Context, project string) (*proto.VerifyTemplates, error)
}

const templateFetchTimeout = 15 * time.Second

// loadTemplates asks the hub, caches a good answer in cacheFile and falls
// back to the cache, then to the built-ins. warn gets why the hub was not
// used ("" when it was).
func loadTemplates(ctx context.Context, hub templateFetcher, project, cacheFile string) (set templateSet, warn string) {
	fctx, cancel := context.WithTimeout(ctx, templateFetchTimeout)
	defer cancel()
	var herr error
	if hub != nil {
		got, err := hub.VerifyTemplates(fctx, project)
		if err == nil && got != nil && len(got.Templates) > 0 {
			if cerr := writeTemplateCache(cacheFile, got.Templates); cerr != nil {
				warn = "could not cache the verify templates: " + cerr.Error()
			}
			return templateSet{List: got.Templates, Origin: "hub"}, warn
		}
		herr = err
		if herr == nil {
			herr = fmt.Errorf("the hub sent no templates")
		}
	}
	if list, err := readTemplateCache(cacheFile); err == nil {
		return templateSet{List: list, Origin: "cache"}, fmt.Sprintf("verify templates from the cache (hub: %v)", herr)
	}
	return builtinSet(), fmt.Sprintf("verify templates built into the runner (hub: %v, no cache)", herr)
}

func writeTemplateCache(file string, list []proto.VerifyTemplate) error {
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err = os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func readTemplateCache(file string) ([]proto.VerifyTemplate, error) {
	b, err := os.ReadFile(file) //nolint:gosec // the runner's own data dir
	if err != nil {
		return nil, err
	}
	var list []proto.VerifyTemplate
	if err = json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("empty template cache")
	}
	return list, nil
}

// VerifyTemplates asks the hub for the tenant's verify templates.
func (c *Client) VerifyTemplates(ctx context.Context, project string) (*proto.VerifyTemplates, error) {
	var out proto.VerifyTemplates
	if err := c.post(ctx, proto.PathVerifyTemplates, proto.VerifyTemplatesRequest{Project: project}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// templateCacheFile is the cache of one project's merged list (HERO-286:
// project templates differ per project).
func templateCacheFile(dataDir, project string) string {
	if project == "" {
		return filepath.Join(dataDir, "verify-templates.json")
	}
	return filepath.Join(dataDir, "verify-templates-"+project+".json")
}

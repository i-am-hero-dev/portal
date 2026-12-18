// Package mcpserver — tools_vault_refs.go checks vault: links when an agent
// writes them (create_task, update_task, add_link). Without it a typo in the
// vault name ("vault:notes/…") is stored and fails only when someone opens
// it; with it the agent learns the right name at once.
package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/vaultlink"
)

// checkVaultRefs refuses vault: URLs whose vault is not one of the tenant's
// vaults. Other URLs pass untouched (the task model validates them). With no
// vault service configured nothing is checked.
func (s *Server) checkVaultRefs(ctx context.Context, urls ...string) error {
	var names []string
	for _, u := range urls {
		if vaultlink.IsRef(u) {
			name, _, err := vaultlink.ParseRef(u)
			if err != nil {
				return errx.Validation(fmt.Sprintf("%q: %s", u, err.Error()))
			}
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if areascope.From(ctx) != nil {
		return errx.Forbidden("vault: links are not available to a token limited to areas")
	}
	if s.vaults == nil {
		return nil
	}
	list, err := s.vaults.List(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	all := make([]string, 0, len(list))
	for _, v := range list {
		have[v.Name] = true
		all = append(all, v.Name)
	}
	sort.Strings(all)
	for _, n := range names {
		if !have[n] {
			return errx.Validation(fmt.Sprintf("no vault %q (names are case-sensitive); your vaults: %s — see vault_list", n, strings.Join(all, ", ")))
		}
	}
	return nil
}

// checkedSource converts the source and checks the vault: URLs in it and in
// links; create_task and update_task call it in place of toModelSource.
func (s *Server) checkedSource(ctx context.Context, src *SourceIO, links []LinkIO) (*model.Source, error) {
	urls := make([]string, 0, len(links)+1)
	for _, l := range links {
		urls = append(urls, l.URL)
	}
	if src != nil {
		urls = append(urls, src.URL)
	}
	if err := s.checkVaultRefs(ctx, urls...); err != nil {
		return nil, err
	}
	return toModelSource(src)
}

// derefLinks is the update_task link list, or none when it was not sent.
func derefLinks(p *[]LinkIO) []LinkIO {
	if p == nil {
		return nil
	}
	return *p
}

// vaultLinkHint teaches agents how to link a file of a vault; it is part of
// the link and source hints and of add_link.
const vaultLinkHint = `A file in one of your vaults (vault_list) is linked as vault:<vault>/<path>: the path from the vault's root folder, ` +
	`with its extension (.md too), names case-sensitive. Example: the note projects/x.md in vault Notes → vault:Notes/projects/x.md; ` +
	`obsidian://open?vault=Notes&file=projects%2Fx → vault:Notes/projects/x.md. It then opens anywhere (web button, vault_link for agents). ` +
	`Use obsidian:// only for files no vault serves (e.g. a secret folder).`

package github

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// CleanMerge reports whether the merge commit sha is its first parent plus
// exactly what the second one changed since ancestor, the only newest commit
// both are built on. Contents and file modes are compared.
//
// This is stricter than an empty `git show --cc`, which also shows nothing when
// a merge throws away the changes of one side. Whatever cannot be told, such as
// a binary file that both sides changed or a file that both may have moved, is
// not clean. It costs up to seven requests.
func (a *AppClient) CleanMerge(ctx context.Context, token, owner, name, sha string, parents []string, ancestor string) (bool, error) {
	if len(parents) != 2 || ancestor == "" {
		return false, nil
	}
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return false, errx.Validation("bad repo")
	}
	repo := "/repos/" + owner + "/" + name
	first, second := parents[0], parents[1]
	var trees [4]tree
	for i, commit := range []string{ancestor, first, second, sha} {
		t, err := a.treeOf(ctx, token, repo, commit)
		if err != nil || t == nil {
			return false, err
		}
		trees[i] = t
	}
	if movesMayClash(trees[0], trees[1], trees[2]) {
		return false, nil
	}
	edited, ok := mergeTrees(trees[0], trees[1], trees[2], trees[3])
	if !ok || len(edited) == 0 {
		return ok, nil
	}
	theirs, from, err := a.changedSince(ctx, token, repo, first, second)
	if err != nil || from != ancestor {
		return false, err
	}
	ours, from, err := a.changedSince(ctx, token, repo, second, first)
	if err != nil || from != ancestor {
		return false, err
	}
	merged, from, err := a.changedSince(ctx, token, repo, first, sha)
	if err != nil || from != first {
		return false, err
	}
	return sameLines(edited, ours, theirs, merged), nil
}

// treeOf lists the files of a commit, nil when GitHub cut the list.
func (a *AppClient) treeOf(ctx context.Context, token, repo, commit string) (tree, error) {
	if !gitsha.Full(commit) {
		return nil, errx.Validation("bad commit sha")
	}
	var out struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
	}
	if _, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, repo+"/git/trees/"+commit+"?recursive=1", "token "+token, nil, &out); err != nil {
		return nil, err
	}
	if out.Truncated {
		return nil, nil //nolint:nilnil // no error and no list: it cannot be told
	}
	t := make(tree, len(out.Tree))
	for _, e := range out.Tree {
		if strings.ContainsRune(e.Path, utf8.RuneError) {
			return nil, nil //nolint:nilnil // two names that are no text can look the same
		}
		if e.Type != "tree" {
			t[e.Path] = treeEntry{mode: e.Mode, sha: e.SHA}
		}
	}
	return t, nil
}

// changedSince lists the files head changed since its common ancestor with
// base, and names that ancestor. A file that GitHub left out has no patch, so
// it is never taken as told.
func (a *AppClient) changedSince(ctx context.Context, token, repo, base, head string) (files []ComparedFile, ancestor string, err error) {
	files, ancestor, err = a.sinceBase(ctx, token, repo, base, head)
	if err != nil || len(files) >= MaxCommitFiles {
		return nil, "", err
	}
	return files, ancestor, nil
}

// sinceBase is what head changed since it left base, and their merge base. The merge base
// is right also when the list of files is cut at MaxCommitFiles.
func (a *AppClient) sinceBase(ctx context.Context, token, repo, base, head string) (files []ComparedFile, ancestor string, err error) {
	var out struct {
		Ancestor struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
		Files []ComparedFile `json:"files"`
	}
	if _, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, repo+"/compare/"+base+"..."+head+"?per_page=1", "token "+token, nil, &out); err != nil {
		return nil, "", err
	}
	return out.Files, out.Ancestor.SHA, nil
}

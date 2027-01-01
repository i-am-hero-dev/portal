package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// protectPathRe: plain relative paths only (no "..", no options for git).
var protectPathRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./-]*$`)

func validProtectPath(f string) bool {
	return protectPathRe.MatchString(f) && !strings.Contains(f, "..") && !strings.HasPrefix(f, "/")
}

// changedProtected returns the protected files whose copy in the run folder
// differs from the default branch. The default-branch side is read from the
// owner's checkout (git show); the agent's side is read as plain bytes from
// the run folder, so no git runs inside the agent's clone. A file absent on
// both sides is unchanged; absent on one side is a change.
func changedProtected(ctx context.Context, p *VerifyPlan) ([]string, error) {
	if len(p.Protect) == 0 {
		return nil, nil
	}
	if p.Checkout == "" {
		return nil, fmt.Errorf("verify protect needs a clone of the run (this folder is not one)")
	}
	base, err := defaultBranch(ctx, p.Checkout)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(p.Folder)
	if err != nil {
		return nil, fmt.Errorf("open the run folder: %w", err)
	}
	defer func() { _ = root.Close() }()
	var changed []string
	for _, f := range p.Protect {
		want, inBase := gitShow(ctx, p.Checkout, base, f)
		got, inRun, odd := readProtected(root, f)
		if odd || inBase != inRun || (inRun && !bytes.Equal(want, got)) {
			changed = append(changed, f)
		}
	}
	return changed, nil
}

// readProtected reads f inside the run folder through root. odd is true when
// any part of the path is a link or a folder where a plain one is expected, or
// the file is over the size cap: all of them count as a change. Not through a
// link, in the file or in a parent folder: the agent could point a protected
// path at any file of the host (HERO-286 review, HERO-344). A missing file is
// not odd (inRun false).
func readProtected(root *os.Root, f string) (data []byte, inRun, odd bool) {
	parts := strings.Split(f, "/")
	for i := range parts {
		sub := strings.Join(parts[:i+1], "/")
		fi, err := root.Lstat(sub)
		if err != nil {
			return nil, false, !errors.Is(err, fs.ErrNotExist)
		}
		last := i == len(parts)-1
		if (last && !fi.Mode().IsRegular()) || (!last && !fi.IsDir()) {
			return nil, false, true
		}
	}
	fh, err := root.Open(f)
	if err != nil {
		return nil, false, true
	}
	defer func() { _ = fh.Close() }()
	data, err = io.ReadAll(io.LimitReader(fh, maxRecipeBytes+1))
	if err != nil || len(data) > maxRecipeBytes {
		return nil, false, true
	}
	return data, true, false
}

// gitShow is the file at ref in the checkout; false when it is not there.
func gitShow(ctx context.Context, checkout, ref, f string) ([]byte, bool) {
	if _, err := Git(ctx, checkout, "cat-file", "-e", ref+":"+f); err != nil {
		return nil, false
	}
	out, err := gitBytes(ctx, checkout, maxRecipeBytes, "show", ref+":"+f)
	if err != nil {
		return nil, false
	}
	return out, true
}

// protectReport is the feedback for the agent when protected files changed.
func protectReport(changed []string) string {
	return fmt.Sprintf("$ (runner) protected check config\nThese files configure the checks and must match the default branch: %s.\nRevert your changes to them; fix the code instead.\n",
		strings.Join(changed, ", "))
}

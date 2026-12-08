package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	var changed []string
	for _, f := range p.Protect {
		want, inBase := gitShow(ctx, p.Checkout, base, f)
		path := filepath.Join(p.Folder, filepath.FromSlash(f))
		// Not through a link: the agent could point a protected path at any
		// file of the host (HERO-286 review). A link or folder is a change.
		if fi, lerr := os.Lstat(path); lerr == nil && !fi.Mode().IsRegular() { //nolint:gosec // G703: validated relative path in the run folder
			changed = append(changed, f)
			continue
		}
		got, err := os.ReadFile(path) //nolint:gosec // G304: validated relative path in the run folder, a regular file
		inRun := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		if inBase != inRun || (inRun && !bytes.Equal(want, got)) {
			changed = append(changed, f)
		}
	}
	return changed, nil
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

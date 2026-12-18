package push

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/vaultlink"
)

// EnrollReply is what a successful pairing returns to the source machine.
type EnrollReply struct {
	Token        string `json:"token"`
	Target       string `json:"target"`
	MaxFileBytes int64  `json:"max_file_bytes"`
}

// ManifestRequest is the source's full list of files.
type ManifestRequest struct {
	Files []Entry `json:"files"`
}

// guardPath is the name check for every path a source sends: the vault's own
// rules (vaultlink.CleanPath) plus, for pushes, no dot segment at all (dot
// folders are never mirrored, and .trash lives there) and sane lengths. The
// disk check (os.Root, no symlinks) comes on top of this, never instead.
func guardPath(p string) error {
	if len(p) > 1024 || !utf8.ValidString(p) {
		return vaultlink.ErrBadPath
	}
	if _, err := vaultlink.CleanPath(p); err != nil {
		return fmt.Errorf("path %q: %w", p, err)
	}
	for _, seg := range strings.Split(p, "/") {
		if len(seg) > 255 || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("path %q: %w", p, vaultlink.ErrBadPath)
		}
	}
	return nil
}

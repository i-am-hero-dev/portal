package runnercli

import (
	"os"
	"path/filepath"
	"strings"
)

// cloneIsOurs says whether f, a registered auto-run clone, is a folder this
// runner made and may delete. The host never runs git in it, so it looks
// with Lstat only (a symlink is never followed):
//   - the clone folder itself is a real directory;
//   - its .git is a real directory, or gone: an agent that deleted .git must
//     not make its own clone un-removable (HERO-216);
//   - if it has an alternates file, it points only at the bound checkout's
//     object store, as `git clone --shared` and makeCloneSafe wrote it.
func cloneIsOurs(f *Folder) bool {
	st, err := os.Lstat(f.Path)
	if err != nil || !st.IsDir() {
		return false
	}
	gitDir := filepath.Join(f.Path, ".git")
	gst, err := os.Lstat(gitDir)
	if os.IsNotExist(err) {
		return true // registered, and nothing in it to confirm
	}
	if err != nil || !gst.IsDir() {
		return false
	}
	alt := filepath.Join(gitDir, "objects", "info", "alternates")
	ast, err := os.Lstat(alt)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !ast.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(alt)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(raw)) == checkoutObjects(f.Checkout)
}

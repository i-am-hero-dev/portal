package github

import "strings"

// movesMayClash reports whether the two sides may have moved files in a way that
// git calls a conflict, although every path alone looks merged:
//
//   - both sides took a file away and one put a new one somewhere: the file may
//     have been moved to two places, or moved here and deleted there;
//   - one side took a whole directory away and put files elsewhere, the other
//     added a file to it: it may belong to the new place.
//
// `git show --cc` shows neither, with or without -M. Git tells a move by how
// alike the texts are. That is not looked at here, so some merges without a
// conflict clash too.
func movesMayClash(base, ours, theirs tree) bool {
	ourNew, theirNew := newPaths(base, ours), newPaths(base, theirs)
	if len(ourNew)+len(theirNew) == 0 {
		return false
	}
	for path := range base {
		_, inOurs := ours[path]
		_, inTheirs := theirs[path]
		if !inOurs && !inTheirs {
			return true
		}
	}
	dirs, ourDirs, theirDirs := dirsOf(base), dirsOf(ours), dirsOf(theirs)
	return addedToGone(theirNew, dirs, ourDirs) && len(ourNew) > 0 ||
		addedToGone(ourNew, dirs, theirDirs) && len(theirNew) > 0
}

// newPaths are the files of t that base has not.
func newPaths(base, t tree) (out []string) {
	for path := range t {
		if _, have := base[path]; !have {
			out = append(out, path)
		}
	}
	return out
}

// addedToGone reports whether one of the added files is in a directory that was
// there before and is gone on the other side.
func addedToGone(added []string, before, other map[string]bool) bool {
	for _, path := range added {
		for dir := parentDir(path); dir != ""; dir = parentDir(dir) {
			if before[dir] && !other[dir] {
				return true
			}
		}
	}
	return false
}

// dirsOf are the directories that hold a file, at any depth.
func dirsOf(t tree) map[string]bool {
	out := map[string]bool{}
	for path := range t {
		for dir := parentDir(path); dir != "" && !out[dir]; dir = parentDir(dir) {
			out[dir] = true
		}
	}
	return out
}

// parentDir is the directory of a path, "" at the top.
func parentDir(path string) string { return path[:max(0, strings.LastIndexByte(path, '/'))] }

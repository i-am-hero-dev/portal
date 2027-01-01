package main

import "strings"

// leftAt is the commit where HEAD left base.
func leftAt(dir, base string) (string, error) {
	from, err := run(dir, "git", "merge-base", base, "HEAD")
	return strings.TrimSpace(from), err
}

// changedFiles are the paths that differ from where HEAD left base, new files
// that git does not know yet included. A renamed file counts by both names.
func changedFiles(dir, base string) ([]string, error) {
	from, err := leftAt(dir, base)
	if err != nil {
		return nil, err
	}
	diff, err := run(dir, "git", "diff", "--name-only", "--no-renames", "-z", from)
	if err != nil {
		return nil, err
	}
	fresh, err := run(dir, "git", "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(diff+fresh, func(r rune) bool { return r == 0 }), nil
}

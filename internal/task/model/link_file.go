// Package model — link_file.go is the link kind "file": one file of a GitHub
// repo at one commit. It never names a branch: what a branch shows changes, and
// a task has to show what its author saw.
package model

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

// ErrFileNeedsSHA refuses a file link that names a branch or a tag.
var ErrFileNeedsSHA = errx.Validation("a commit SHA is needed: a file is linked at one commit, not at a branch. Open the file on GitHub, press y and copy the address. To link the branch page as an ordinary link, use the kind doc")

// errFileURL refuses a link of kind file that is not a GitHub file at all.
var errFileURL = errx.Validation("the url of a file link is https://github.com/<owner>/<repo>/blob/<commit sha>/<path>")

// maxFilePath bounds the path of a linked file.
const maxFilePath = 500

// commitRe is a commit id, whole or shortened as git prints it. A shortened
// one is made whole when the file is read; a branch that is named like one is
// refused there.
var commitRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// RepoFile is a file of a GitHub repo at a commit.
type RepoFile struct {
	Repo string // owner/name as written in the link
	SHA  string // 7 to 40 lower-case hex characters
	Path string // from the root of the repo, unescaped
}

// Key says which file it is, in one spelling. Two links that differ only in the
// fragment (#L10) or the case of the repo name are the same file.
func (f RepoFile) Key() string { return strings.ToLower(f.Repo) + "@" + f.SHA + ":" + f.Path }

// URL is the page of the file on GitHub.
func (f RepoFile) URL() string {
	parts := strings.Split(f.Path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "https://github.com/" + f.Repo + "/blob/" + f.SHA + "/" + strings.Join(parts, "/")
}

// ParseRepoFile reads the address of a file on GitHub. ErrFileNeedsSHA means
// that it is one, but at a branch or a tag; any other error that it is not one.
func ParseRepoFile(raw string) (RepoFile, error) {
	_, u, err := ParseLinkURL(raw)
	if err != nil {
		return RepoFile{}, err
	}
	host := strings.ToLower(u.Host)
	web := strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "http")
	if !web || (host != "github.com" && host != "www.github.com") {
		return RepoFile{}, errFileURL
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) < 5 || parts[2] != "blob" || !reponame.ValidPart(parts[0]) || !reponame.ValidPart(parts[1]) {
		return RepoFile{}, errFileURL
	}
	sha := strings.ToLower(parts[3])
	if !commitRe.MatchString(sha) {
		return RepoFile{}, ErrFileNeedsSHA
	}
	for i := 4; i < len(parts); i++ {
		if parts[i], err = url.PathUnescape(parts[i]); err != nil || !validPathPart(parts[i]) {
			return RepoFile{}, errx.Validation("the path of the file is not valid")
		}
	}
	f := RepoFile{Repo: parts[0] + "/" + parts[1], SHA: sha, Path: strings.Join(parts[4:], "/")}
	if len(f.Path) > maxFilePath {
		return RepoFile{}, errx.Validation("the path of the file must be 500 characters or less")
	}
	return f, nil
}

// validPathPart refuses what would climb out of the repo in a request path.
func validPathPart(s string) bool {
	if s == "" || s == "." || s == ".." || strings.Contains(s, "/") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// SettleFileLinks decides which links of a normalized list are files: those of
// kind file, and a GitHub file address without a kind of its own. A link that is
// already on the task (old) stays what it was, so a list with an older link to a
// branch can still be sent again.
func SettleFileLinks(old, links []Link) error {
	was := make(map[string]string, len(old))
	for i := range old {
		was[old[i].URL] = old[i].Kind
	}
	for i := range links {
		l := &links[i]
		if kind, known := was[l.URL]; known && kind == l.Kind {
			continue
		}
		if l.Kind != LinkFile && l.Kind != LinkOther {
			continue
		}
		_, err := ParseRepoFile(l.URL)
		switch {
		case err == nil:
			l.Kind = LinkFile
		case l.Kind == LinkFile || errors.Is(err, ErrFileNeedsSHA):
			return linkErr(i, len(links), err)
		}
	}
	return nil
}

// RepoFile is the file a link of kind file points at.
func (l *Link) RepoFile() (RepoFile, bool) {
	if l.Kind != LinkFile {
		return RepoFile{}, false
	}
	f, err := ParseRepoFile(l.URL)
	return f, err == nil
}

// FileKeys lists the files that the links point at, each once.
func FileKeys(links []Link) []string {
	var keys []string
	seen := map[string]bool{}
	for i := range links {
		if f, ok := links[i].RepoFile(); ok && !seen[f.Key()] {
			seen[f.Key()] = true
			keys = append(keys, f.Key())
		}
	}
	return keys
}

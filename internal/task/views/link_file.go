package views

import (
	"net/url"
	"path"
	"strconv"
	"strings"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task/model"
)

// LinkedFile is what the Links panel shows of a repo file under its link.
type LinkedFile struct {
	Reading bool   // the background read has not answered yet
	Problem string // why there is no copy
	Kind    repofile.Kind
	Name    string // of the file, without its folders
	// Width and Height of a picture, "" when not known.
	Width, Height string
	// Src is the copy on our own origin; ID an element id that stays the same
	// for the same copy.
	Src, ID string
}

// WithFiles adds the stored copies (by model.RepoFile.Key) to the file links.
func (d LinkPanelData) WithFiles(stored map[string]*repofile.File) LinkPanelData {
	for i := range d.Links {
		f, ok := linkedFile(d.Links[i])
		if !ok {
			continue
		}
		got := stored[f.Key()]
		switch {
		case got == nil:
			d.Links[i].File = &LinkedFile{Reading: true}
		case !got.Ready():
			d.Links[i].File = &LinkedFile{Problem: got.Problem}
		default:
			d.Links[i].File = &LinkedFile{
				Kind: got.Kind, Name: path.Base(got.Path), ID: domKey("link-file", got.ID.Hex()+d.Links[i].URL+d.Links[i].Title),
				Width: pixels(got.Width), Height: pixels(got.Height),
				Src: "/tasks/" + url.PathEscape(d.TaskID) + "/repo-files/" + got.ID.Hex(),
			}
		}
	}
	return d
}

func linkedFile(l LinkItem) (model.RepoFile, bool) { //nolint:gocritic // a row is passed by value like in the template
	link := model.Link{Kind: l.Kind, URL: l.URL}
	return link.RepoFile()
}

func pixels(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// pathTail is a path that fits a row of the panel: a long one loses its first
// folders, never the name of the file. The whole path is in the row's tooltip.
func pathTail(p string) string {
	const fits = 40
	for len(p) > fits {
		_, rest, ok := strings.Cut(strings.TrimPrefix(p, "…/"), "/")
		if !ok {
			break
		}
		p = "…/" + rest
	}
	return p
}

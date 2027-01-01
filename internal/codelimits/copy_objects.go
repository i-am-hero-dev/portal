package codelimits

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Only these are objects. Nothing else of the folder reaches the copy, so git is not told
// there of another place, however a disk that folds names spells it.
var (
	looseName = regexp.MustCompile(`^objects(/[0-9a-f]{2}(/[0-9a-f]+)?)?$`)
	packName  = regexp.MustCompile(`^objects/pack(/[A-Za-z0-9][A-Za-z0-9._-]*\.(pack|idx))?$`)
)

// maxRepacks is how often the packs are copied again when git replaces them meanwhile.
const maxRepacks = 3

// copyObjects copies the objects: an alternate would have git follow folders that can move.
func copyObjects(common *os.File, own string, left *int64) error {
	loose := &copier{own: own, left: left, take: takeLoose}
	if err := loose.folder(common, "objects"); err != nil {
		return err
	}
	packs := &copier{own: own, left: left, take: takePack, vanished: errVanished}
	var err error
	before := *left // an attempt that starts again does not count
	for range maxRepacks {
		if err = os.RemoveAll(filepath.Join(own, "objects", "pack")); err != nil {
			return err
		}
		*left = before
		if err = packs.folder(common, "objects/pack"); !errors.Is(err, errVanished) {
			break
		}
	}
	return err
}

// takeLoose enters objects/info only to refuse a clone that borrows objects.
func takeLoose(rel string, link bool) (bool, error) {
	low := strings.ToLower(rel)
	switch {
	case link:
		return false, refusedLink(rel)
	case low == "objects/info/alternates" || low == "objects/info/http-alternates":
		return false, fmt.Errorf("the clone borrows objects from another one (%s), which the checker does not read", rel)
	case low == "objects/info":
		return true, nil
	}
	return looseName.MatchString(rel), nil
}

func takePack(rel string, link bool) (bool, error) {
	if link {
		return false, refusedLink(rel)
	}
	return packName.MatchString(rel), nil
}

func refusedLink(rel string) error {
	return fmt.Errorf("%s of the clone is a link, which the checker does not follow", rel)
}

// sharedIndexes are the names of the split index files of a git folder.
func sharedIndexes(gitDir *os.File) ([]string, error) {
	dir, err := openBelow(gitDir, ".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }() //nolint:errcheck // only read
	names, err := dir.Readdirnames(-1)
	var shared []string
	for _, name := range names {
		if strings.HasPrefix(name, "sharedindex.") {
			shared = append(shared, name)
		}
	}
	return shared, err
}

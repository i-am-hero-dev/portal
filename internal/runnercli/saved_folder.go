package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

var errRunFolder = errors.New("the session's folder belongs to an earlier run: use Resume or Take over there")

// savedFolder checks the folder a scheduled message wants its session in: a
// folder of this machine that is still there. Folders under the runner's data
// dir are refused: agents wrote those, and Claude loads the settings of the
// folder it opens.
func savedFolder(path, dataDir string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("the session's folder is not an absolute path")
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("the session's folder is not on this machine any more")
	}
	if fi, serr := os.Stat(dir); serr != nil || !fi.IsDir() {
		return "", errors.New("the session's folder is not a folder any more")
	}
	data, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", fmt.Errorf("runner data folder: %w", err)
	}
	rel, err := filepath.Rel(data, dir)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return "", errRunFolder
	}
	return dir, nil
}

// boxFolder is savedFolder for a session in a sandbox, which gets the folder
// mounted. A folder that holds the home or the runner's own files would hand
// the agent every key on the machine.
func boxFolder(path string, cfg *Config) (string, error) {
	dir, err := savedFolder(path, cfg.DataDir)
	if errors.Is(err, errRunFolder) {
		return "", errors.New("the session's folder belongs to an earlier run of the runner: schedule the message for a session in a project folder")
	}
	if err != nil {
		return "", err
	}
	if strings.Contains(dir, ":") {
		return "", errors.New("the session's folder has a colon in its path: Docker cannot mount it")
	}
	config, err := ConfigPath()
	if err != nil {
		return "", err
	}
	for _, own := range []string{homeDir(), cfg.DataDir, filepath.Dir(config)} {
		if real, rerr := filepath.EvalSymlinks(own); rerr == nil {
			own = real
		}
		if rel, rerr := filepath.Rel(dir, own); rerr != nil || filepath.IsLocal(rel) {
			return "", errors.New("the session's folder is or contains your home folder or the runner's own files: without herdr a session starts only in a project folder")
		}
	}
	return dir, nil
}

// typedText drops control and format characters except new lines and tabs:
// herdr types the text into a terminal, where they would act as keys.
func typedText(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
}

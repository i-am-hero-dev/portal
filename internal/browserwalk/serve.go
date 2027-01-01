package browserwalk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/chromedp/chromedp"
)

// The desk is the folder that the walker and the browser share:
//
//	ask/<id>     a request: its words, each ended by a zero byte
//	answer/<id>  the answer; its first line is "ok" or "failed"
//	shots/       the screenshots
//
// Whoever writes a file puts it there whole, by a rename. The walker owns the folder, so
// every path is opened below it and a link does not lead out.
const (
	askDir    = "ask"
	answerDir = "answer"
	shotsDir  = "shots"
	// ScriptName is the program that the walker calls, see Script.
	ScriptName = "browser"
)

const (
	maxAsk   = 64 << 10
	maxShots = 300
)

var askID = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,10}$`)

// Script asks the browser from a plain shell and prints the answer.
const Script = `#!/bin/sh
# browser <role> <what> ...: asks the browser that is signed in as the role.
desk=$(dirname "$0")
[ $# -gt 0 ] || { cat "$desk/usage.txt"; exit 2; }
id=$(date +%s)-$$
printf '%s\0' "$@" > "$desk/ask/.$id" && mv "$desk/ask/.$id" "$desk/ask/$id" || exit 2
n=0
while [ ! -f "$desk/answer/$id" ]; do
  n=$((n + 1))
  [ $n -gt 450 ] && { echo "the browser did not answer in 90 seconds"; exit 2; }
  sleep 0.2
done
tail -n +2 "$desk/answer/$id"
[ "$(head -n 1 "$desk/answer/$id")" = ok ]
`

// MakeDesk prepares the folder for a walker.
func MakeDesk(dir string) error {
	for _, d := range []string{askDir, answerDir, shotsDir} {
		if err := os.MkdirAll(dir+"/"+d, 0o700); err != nil {
			return fmt.Errorf("make the desk: %w", err)
		}
	}
	if err := os.WriteFile(dir+"/usage.txt", []byte(Usage+"\n"), 0o600); err != nil {
		return fmt.Errorf("make the desk: %w", err)
	}
	if err := os.WriteFile(dir+"/"+ScriptName, []byte(Script), 0o700); err != nil { //nolint:gosec // G306: it is a program
		return fmt.Errorf("make the desk: %w", err)
	}
	return nil
}

// serve answers requests, one after the other, until ctx ends.
func (w *walk) serve(ctx context.Context) error {
	desk, err := os.OpenRoot(w.cfg.Desk)
	if err != nil {
		return fmt.Errorf("open the desk: %w", err)
	}
	defer desk.Close() //nolint:errcheck // read and written file by file
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		ids, err := asked(desk)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err = w.answer(desk, id); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// asked lists the open requests, the oldest first.
func asked(desk *os.Root) ([]string, error) {
	all, err := fs.ReadDir(desk.FS(), askDir)
	if err != nil {
		return nil, fmt.Errorf("read the desk: %w", err)
	}
	var ids []string
	for _, e := range all {
		if e.Type().IsRegular() && askID.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (w *walk) answer(desk *os.Root, id string) error {
	text, err := "", error(nil)
	args, err := readAsk(desk, askDir+"/"+id)
	if err == nil {
		text, err = w.act(args)
	}
	if err == nil {
		why, werr := w.credit(args[0], args[1])
		if werr != nil {
			return werr
		}
		if why != "" {
			text += "\nThis step does not count: " + why + ".\n"
		}
	}
	if err != nil {
		text = "failed\n" + err.Error() + "\n"
	} else {
		text = "ok\n" + text
	}
	// The request goes first: when the answer cannot be written it is not done twice.
	if err = desk.Remove(askDir + "/" + id); err != nil {
		return fmt.Errorf("take the request: %w", err)
	}
	part := answerDir + "/." + id
	if err = desk.WriteFile(part, []byte(text), 0o600); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	if err = desk.Rename(part, answerDir+"/"+id); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}

// stepsFile is where the steps are noted: the walker cannot write there.
func (w *walk) stepsFile() string { return filepath.Join(w.cfg.OutDir, StepsFile) }

func readAsk(desk *os.Root, name string) ([]string, error) {
	// The walker may have put a named pipe in place of the file: a plain open would wait.
	f, err := desk.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("read the request: %w", err)
	}
	defer f.Close() //nolint:errcheck // only read
	raw, err := io.ReadAll(io.LimitReader(f, maxAsk+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("read the request: %w", err)
	case len(raw) > maxAsk:
		return nil, errors.New("the request is too long")
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), nil
}

func (w *walk) shot(ctx context.Context, role string) (string, error) {
	if w.shots >= maxShots {
		return "", fmt.Errorf("there are %d screenshots already", maxShots)
	}
	png, err := chromedp.Run(ctx, chromedp.FullScreenshot(100))
	if err != nil {
		return "", fmt.Errorf("screenshot: %w", err)
	}
	desk, err := os.OpenRoot(w.cfg.Desk)
	if err != nil {
		return "", fmt.Errorf("open the desk: %w", err)
	}
	defer desk.Close() //nolint:errcheck // see serve
	w.shots++
	name := fmt.Sprintf("%s/%03d-%s.png", shotsDir, w.shots, role)
	if err = desk.WriteFile(name, png, 0o600); err != nil {
		return "", fmt.Errorf("save the screenshot: %w", err)
	}
	return "file: " + name + " (below the folder of this program)\n", nil
}

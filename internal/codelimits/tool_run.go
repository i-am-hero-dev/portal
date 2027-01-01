package codelimits

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const (
	serverDir = "internal/mcpserver"
	listTest  = "TestToolList"
	everyTest = "TestToolList_HasEveryTool"
	// ToolListDiffers is the line, of its own, by which TestToolList says that the written
	// list is not true. Nothing else it says or fails with is a finding.
	ToolListDiffers = "tool-list-differs"
)

// StaleToolList says what is wrong with the written tool list, by the tests of the server.
// Only when Go code or the list changed: the tests have to be compiled for it.
func StaleToolList(root, base string) ([]string, error) {
	if has, err := hasServer(root); err != nil || !has {
		return nil, err
	}
	d, err := readDiff(root, base)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(d.files, func(f fileDiff) bool {
		return strings.HasSuffix(f.path, ".go") || f.path == "go.mod" || strings.HasPrefix(f.path, toolList)
	}) {
		return nil, nil
	}
	// Never a cached pass: the test reads the list in a way that the test cache does not see.
	cmd := exec.CommandContext(stopping, "go", "test", "-json", "-count=1", "-cover=false", "-run", "^("+listTest+"|"+everyTest+")$", "./"+serverDir)
	cmd.WaitDelay = 5 * time.Second // a test that outlives go holds the output open
	// A setting of make tool-list would have the test write the list that it is to compare.
	cmd.Dir, cmd.Env = root, slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "WRITE_TOOL_LIST=") })
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	return toolListResult(out.Bytes(), errs.String(), err)
}

// hasServer: any Go file of it, so that a server whose comparison was deleted is still one.
func hasServer(root string) (bool, error) {
	entries, err := ListConfined(root, serverDir)
	if gone(err) {
		return false, nil
	}
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasSuffix(e.Name(), ".go") }), err
}

// testRun is what go test -json said: how each test and the package ended.
type testRun struct {
	ended   map[string]string // by the name of the test, "" for the package
	said    []string          // the lines of TestToolList
	all     strings.Builder
	differs bool
	after   bool // the package said more than that it failed, after its last test ended
}

func readRun(out []byte) *testRun {
	r := &testRun{ended: map[string]string{}}
	for raw := range bytes.Lines(out) {
		var event struct{ Action, Test, Output string }
		if json.Unmarshal(raw, &event) != nil {
			r.all.Write(raw)
			continue
		}
		switch event.Action {
		case "pass", "fail", "skip":
			r.ended[event.Test] = event.Action
			if event.Test != "" {
				r.after = false
			}
		}
		r.all.WriteString(event.Output)
		switch {
		case event.Test == "" && event.Output != "" && len(r.ended) > 0:
			r.after = r.after || event.Output != "FAIL\n" && event.Output != "PASS\n" && !strings.HasPrefix(event.Output, "FAIL\t")
		case event.Test != listTest || event.Output == "":
		case event.Output == ToolListDiffers+"\n":
			r.differs = true
		case !strings.HasPrefix(event.Output, "=== ") && !strings.HasPrefix(event.Output, "--- "):
			r.said = append(r.said, strings.TrimSuffix(event.Output, "\n"))
		}
	}
	return r
}

// toolListResult: both tests and the package ended, nothing failed after them, and the line of
// the difference is there. Any other failure is a check that failed.
func toolListResult(out []byte, stderr string, err error) ([]string, error) {
	r := readRun(out)
	var exit *exec.ExitError
	switch list, every, all := r.ended[listTest], r.ended[everyTest], r.ended[""]; {
	case err == nil && !r.differs && list == "pass" && every == "pass" && all == "pass":
		return nil, nil
	case errors.As(err, &exit) && r.differs && !r.after && list == "fail" && every == "pass" && all == "fail":
		return []string{"the list of the MCP tools:\n" + strings.Join(r.said, "\n")}, nil
	}
	return nil, fmt.Errorf("the test of the tool list did not run or did not end (%v):\n%s%s", err, r.all.String(), stderr)
}

package runnercli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// list asks the kernel for each process by its number: a list as text, such as
// that of ps, mixes the numbers with what a program puts into its own arguments.
func (p *testProcesses) list(ctx context.Context, marked string) ([]processLine, error) {
	all, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	var list []processLine
	for _, f := range all {
		pid, nerr := strconv.Atoi(f.Name())
		if nerr != nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("list the processes: %w", ctx.Err())
		}
		dir := "/proc/" + f.Name()
		stat, serr := os.ReadFile(filepath.Join(dir, "stat")) //nolint:gosec // a number below /proc
		if serr != nil {
			p.unread(f.Name(), "stat", serr)
			continue
		}
		parent, live := parentOf(stat)
		if !live {
			continue
		}
		list = append(list, newProcessLine(pid, parent, p.texts(dir, "cmdline"), p.texts(dir, "environ"), marked))
	}
	return list, nil
}

// texts reads a file of a process that holds texts, none when it cannot be read whole.
func (p *testProcesses) texts(dir, field string) []string {
	b, err := os.ReadFile(filepath.Join(dir, field)) //nolint:gosec // a file below /proc
	if err != nil {
		p.unread(filepath.Base(dir), field, err)
		return nil
	}
	return splitTexts(b)
}

// folders returns the working folder of each process by its number.
func (p *testProcesses) folders(context.Context) (map[string]string, error) {
	links, err := filepath.Glob("/proc/[0-9]*/cwd")
	if err != nil {
		return nil, fmt.Errorf("list the working folders of processes: %w", err)
	}
	at := make(map[string]string, len(links))
	for _, l := range links {
		pid := filepath.Base(filepath.Dir(l))
		folder, err := os.Readlink(l)
		if err != nil {
			p.unread(pid, "cwd", err)
			continue
		}
		at[pid] = folder
	}
	return at, nil
}

// parentOf reads /proc/PID/stat: number, (name), state, parent. The name may hold any
// text, also a bracket.
func parentOf(stat []byte) (parent int, live bool) {
	f := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(f) < 2 || f[0] == "Z" || f[0] == "X" {
		return 0, false
	}
	parent, err := strconv.Atoi(f[1])
	return parent, err == nil
}

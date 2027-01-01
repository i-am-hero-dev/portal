package runnercli

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB in <sys/proc.h>

// list asks the kernel for each process by its number: a list as text, such as
// that of ps, mixes the numbers with what a program puts into its own arguments.
func (p *testProcesses) list(_ context.Context, marked string) ([]processLine, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	list := make([]processLine, 0, len(all))
	for i := range all {
		if all[i].Proc.P_stat == zombie { // ended, holds nothing
			continue
		}
		pid := int(all[i].Proc.P_pid)
		var args, env []string
		if raw, rerr := unix.SysctlRaw("kern.procargs2", pid); rerr != nil {
			p.unread(strconv.Itoa(pid), "arguments", rerr)
		} else {
			args, env = argsAndEnv(raw)
		}
		list = append(list, newProcessLine(pid, int(all[i].Eproc.Ppid), args, env, marked))
	}
	return list, nil
}

// folders returns the working folder of each process of the user by its number.
func (p *testProcesses) folders(ctx context.Context) (map[string]string, error) {
	out, err := exec.CommandContext(ctx, "lsof", "-w", "-a", "-u", strconv.Itoa(os.Getuid()), "-d", "cwd", "-Fpn").Output() //nolint:gosec // fixed arguments
	if err != nil && (len(out) == 0 || ctx.Err() != nil) { // nothing, or it was stopped halfway
		return nil, fmt.Errorf("list the working folders of processes: %w", errors.Join(err, ctx.Err()))
	}
	if err != nil { // also when one process ended meanwhile
		p.unread("", "cwd", err)
	}
	return foldersIn(string(out)), nil
}

// foldersIn reads what lsof -Fpn prints: a line with p and the number of a process, then
// one with n and its folder. A line without its end was cut off: its path may be the
// beginning of another one.
func foldersIn(out string) map[string]string {
	at, pid := map[string]string{}, ""
	for text := range strings.Lines(out) {
		line, whole := strings.CutSuffix(text, "\n")
		if !whole {
			break
		}
		switch {
		case strings.HasPrefix(line, "p"):
			pid = line[1:]
		case strings.HasPrefix(line, "n"):
			at[pid] = line[1:]
		}
	}
	return at
}

// argsAndEnv reads a KERN_PROCARGS2: the number of arguments, the path of the program,
// the arguments, the environment. Each text ends with a zero byte, which none can hold.
func argsAndEnv(raw []byte) (args, env []string) {
	const numberSize = 4
	if len(raw) < numberSize {
		return nil, nil
	}
	count := int(binary.NativeEndian.Uint32(raw))
	_, rest, _ := bytes.Cut(raw[numberSize:], []byte{0})
	texts := splitTexts(bytes.TrimLeft(rest, "\x00"))
	count = min(max(0, count), len(texts))
	return texts[:count], texts[count:]
}

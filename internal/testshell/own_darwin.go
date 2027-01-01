package testshell

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// macOS notes for each process which one is responsible for it (it decides whose
// permissions count). A child inherits that and keeps it when its parent ends. The two
// functions are not in the headers; Chromium, Qt and LLDB use them too. They are looked
// up at run time, so a system without them still starts this program.
var responsibility = sync.OnceValue(func() (f struct{ of, disclaim, attrInit, spawn uintptr }) {
	f.of = symbol("responsibility_get_pid_responsible_for_pid")
	f.disclaim = symbol("responsibility_spawnattrs_setdisclaim")
	f.attrInit, f.spawn = symbol("posix_spawnattr_init"), symbol("posix_spawn")
	return f
})

// Responsible is the process responsible for pid, 0 when that is not known.
func Responsible(pid int) int {
	f := responsibility()
	if f.of == 0 {
		return 0
	}
	r, _, _ := syscallN(f.of, uintptr(pid), 0, 0) //nolint:errcheck // -1: no such process
	return max(0, int(int32(r)))
}

// own replaces this process by the same program with the same number, now responsible
// for itself and for all that it starts.
func own(args []string) error {
	if len(args) == 3 && args[2] == again {
		if Responsible(os.Getpid()) != os.Getpid() {
			return errors.New("macOS did not make this process responsible for itself")
		}
		return nil
	}
	f := responsibility()
	if f.of == 0 || f.disclaim == 0 || f.attrInit == 0 || f.spawn == 0 {
		return errors.New("this macOS does not tell which process is responsible for another")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path, err := syscall.BytePtrFromString(exe)
	if err != nil {
		return err
	}
	argv, err := syscall.SlicePtrFromStrings(append(append([]string{exe, Name}, args...), again))
	if err != nil {
		return err
	}
	env, err := syscall.SlicePtrFromStrings(os.Environ())
	if err != nil {
		return err
	}
	const setExec = 0x40 // POSIX_SPAWN_SETEXEC: like exec, no new process
	flags := symbol("posix_spawnattr_setflags")
	at := uintptr(unsafe.Pointer(&spawnAttr)) //nolint:gosec // a variable of the package does not move
	for _, call := range [][3]uintptr{{f.attrInit, at, 0}, {flags, at, setExec}, {f.disclaim, at, 1}} {
		if r, _, _ := syscallN(call[0], call[1], call[2], 0); r != 0 { //nolint:errcheck // these return the error
			return fmt.Errorf("prepare the start: %w", syscall.Errno(r))
		}
	}
	r, _, _ := syscallN6(f.spawn, 0, uintptr(unsafe.Pointer(path)), 0, at, uintptr(unsafe.Pointer(&argv[0])), uintptr(unsafe.Pointer(&env[0]))) //nolint:errcheck,gosec // as in the syscall package; it returns only with an error
	return fmt.Errorf("start again: %w", syscall.Errno(r))
}

// spawnAttr is a posix_spawnattr_t, which is one pointer.
var spawnAttr uintptr

func replaceFD(from, to int) error { return syscall.Dup2(from, to) }

// symbol is the address of a function of libSystem, 0 when it has none of that name.
func symbol(name string) uintptr {
	at, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0
	}
	const everywhere = ^uintptr(1)                                             // RTLD_DEFAULT, -2
	r, _, _ := syscallN(dlsymAddr, everywhere, uintptr(unsafe.Pointer(at)), 0) //nolint:errcheck,gosec // 0 says it
	return r
}

// The way golang.org/x/sys calls libSystem without cgo.

//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

var dlsymAddr uintptr // set in dlsym_darwin.s

//go:linkname syscallN syscall.syscall
func syscallN(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname syscallN6 syscall.syscall6
func syscallN6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

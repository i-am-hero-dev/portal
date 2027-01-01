package runnercli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// lock keeps two runners apart, such as an old one that still ends; nil: the other has it.
func (g *goCacheFolders) lock() (unlock func(), err error) {
	if err = os.MkdirAll(filepath.Dir(g.file), 0o700); err != nil {
		return nil, fmt.Errorf("lock the Go build cache: %w", err)
	}
	f, err := os.OpenFile(g.file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock the Go build cache: %w", err)
	}
	fd := int(f.Fd()) //nolint:gosec // a file descriptor fits
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() //nolint:errcheck // nothing was written
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil //nolint:nilnil // said above
		}
		return nil, fmt.Errorf("lock the Go build cache: %w", err)
	}
	return func() {
		// Closing is not enough: a process that begins right now has a copy for a moment.
		_ = syscall.Flock(fd, syscall.LOCK_UN) //nolint:errcheck // closing the file releases it anyway
		_ = f.Close()                          //nolint:errcheck // nothing was written
	}, nil
}

// save stores the state, and its copy with the old value beside the folders.
func (g *goCacheFolders) save(st *cacheState, off bool) error {
	err := st.save(g.file)
	if err == nil && !off {
		err = st.save(filepath.Join(st.builds(), wasFile))
	}
	if g.unsaved = nil; err != nil {
		g.unsaved = st // the next look needs to know when each folder was left
	}
	return err
}

// forget ends it: the old value is back and all folders are gone.
func (g *goCacheFolders) forget(st *cacheState) error {
	err := os.Remove(filepath.Join(st.builds(), wasFile))
	_ = os.Remove(st.builds()) //nolint:errcheck // only when it is empty
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return errors.Join(err, os.Remove(g.file))
}

package runnercli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// oldCache is a cache folder that is emptied where it is. A build can begin to use it at any
// moment, so only what was there before is removed: a file that a build writes meanwhile is
// never touched, and when there is one, the removal stops. Nothing outside the folder is
// read or removed, whatever links it has.
type oldCache struct {
	root   *os.Root
	shards [256]cacheShard
	beside []string        // the paths of what is there beside the shards and Go's own notes
	stays  map[string]bool // the index entries that could not be removed
	turn   partTurn        // taken for each part that is removed
}

// cacheShard is one of the 256 folders of a cache.
type cacheShard struct {
	names map[string]bool // what was there before, true = it goes
	// seen is the time of the folder when nothing else was in it, zero = not known.
	seen time.Time
}

// shardSettled is how old the time of a folder has to be before it says that nothing was
// written since: some file systems keep it in steps of a second. The tests take a moment.
var shardSettled = 2 * time.Second

// openCache opens the cache at dir, which has to be a folder itself and no link to one.
func openCache(dir string) (*oldCache, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	there, lerr := os.Lstat(dir)
	if err = errors.Join(err, lerr); err == nil && !os.SameFile(opened, there) {
		err = fmt.Errorf("%s is a link", dir)
	}
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return &oldCache{root: root}, nil
}

func shardName(n int) string { return fmt.Sprintf("%02x", n) }

// shardOf is the number of the shard of an entry, whose name begins with a hash.
func shardOf(entry string) int {
	n, _ := strconv.ParseUint(entry[:2], 16, 8) //nolint:errcheck // goCacheEntry matched it
	return int(n)
}

// dropIndex removes the index entries: from then on nobody finds an output in the cache.
// One that cannot be removed is a trouble and stays.
func (c *oldCache) dropIndex(trouble *cacheTrouble) error {
	c.stays = map[string]bool{}
	for n := range c.shards {
		end, err := c.turn.take()
		if err != nil {
			return err
		}
		err = c.dropShardIndex(shardName(n), trouble)
		end()
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *oldCache) dropShardIndex(shard string, trouble *cacheTrouble) error {
	files, _, err := c.read(shard)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !isIndex(f) {
			continue
		}
		if err = c.root.Remove(shard + "/" + f.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			trouble.add(err)
			c.stays[f.Name()] = true
		}
	}
	return nil
}

// note remembers what is there now. It fails when it cannot be read which outputs Go still
// finds by the entries that stay.
func (c *oldCache) note() error {
	known := map[string]bool{cacheReadme: true, cacheTrim: true}
	for n := range c.shards {
		known[shardName(n)] = true
		files, _, err := c.read(shardName(n))
		if err != nil {
			return err
		}
		c.shards[n].names = make(map[string]bool, len(files))
		for _, f := range files {
			// Another index entry by now is of a build that has just begun.
			if stays := c.stays[f.Name()]; stays || !isIndex(f) {
				c.shards[n].names[f.Name()] = !stays
			}
		}
	}
	// After the lists: an output that such an entry names later is not in them.
	for entry := range c.stays {
		text, err := c.root.ReadFile(entry[:2] + "/" + entry)
		if err != nil {
			return err
		}
		if out := outputIn(text); out != "" {
			if names := c.shards[shardOf(out)].names; names[out] {
				names[out] = false
			}
		}
	}
	files, err := fs.ReadDir(c.root.FS(), ".")
	for _, f := range files {
		if known[f.Name()] || err != nil {
			continue
		}
		if !f.IsDir() {
			c.beside = append(c.beside, f.Name())
			continue
		}
		err = fs.WalkDir(c.root.FS(), f.Name(), func(path string, _ fs.DirEntry, werr error) error {
			c.beside = append(c.beside, path)
			return werr
		})
	}
	return err
}

func isIndex(f fs.DirEntry) bool {
	return f.Type().IsRegular() && goCacheEntry.MatchString(f.Name()) && strings.HasSuffix(f.Name(), cacheIndex)
}

// read lists a shard and tells when it was changed last, both empty when it is no folder.
func (c *oldCache) read(shard string) (files []fs.DirEntry, at time.Time, err error) {
	info, err := c.root.Lstat(shard)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
		return nil, at, nil
	}
	if err == nil {
		files, err = fs.ReadDir(c.root.FS(), shard)
	}
	if err != nil {
		return nil, at, err
	}
	return files, info.ModTime(), nil
}

// written: a build has put something there since the note.
func (c *oldCache) written() (bool, error) {
	for n := range c.shards {
		s := &c.shards[n]
		if !s.seen.IsZero() {
			info, err := c.root.Lstat(shardName(n))
			if err == nil && info.ModTime().Equal(s.seen) {
				continue
			}
		}
		began := time.Now()
		files, at, err := c.read(shardName(n))
		if err != nil {
			return false, err
		}
		for _, f := range files {
			if _, noted := s.names[f.Name()]; !noted {
				return true, nil
			}
		}
		if s.seen = at; began.Sub(at) < shardSettled {
			s.seen = time.Time{}
		}
	}
	return false, nil
}

// clear removes what was noted and leaves an empty cache. done is false when a build has
// written there: the rest stays. What cannot be removed does not keep the rest. step is
// called after each shard, trouble is what went wrong before.
func (c *oldCache) clear(trouble cacheTrouble, step testStep) (done bool, err error) {
	for n := range c.shards {
		end, terr := c.turn.take()
		if terr != nil {
			return false, errors.Join(terr, trouble.err())
		}
		used, werr := c.written() // after the wait: a build can have begun meanwhile
		if !used && werr == nil {
			c.clearShard(n, &trouble)
		}
		end()
		if used || werr != nil {
			return false, errors.Join(werr, trouble.err())
		}
		step.call()
	}
	if used, werr := c.written(); used || werr != nil {
		return false, errors.Join(werr, trouble.err())
	}
	for _, path := range slices.Backward(c.beside) { // a folder comes after what is in it
		if err = c.root.Remove(path); !errors.Is(err, syscall.ENOTEMPTY) { // somebody wrote there
			trouble.add(err)
		}
	}
	return trouble.first == nil, trouble.err()
}

func (c *oldCache) clearShard(n int, trouble *cacheTrouble) {
	shard := shardName(n)
	info, err := c.root.Lstat(shard)
	if err == nil && !info.IsDir() { // a link: only itself goes
		if err = c.root.Remove(shard); err == nil {
			err = fs.ErrNotExist
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		if err = c.root.Mkdir(shard, 0o755); !errors.Is(err, fs.ErrExist) {
			trouble.add(err)
		}
		return
	}
	if err != nil {
		trouble.add(err)
		return
	}
	for name, goes := range c.shards[n].names {
		if goes {
			trouble.add(c.root.RemoveAll(shard + "/" + name))
		}
	}
}

// testStep is where a test gets in between.
type testStep func()

func (s testStep) call() {
	if s != nil {
		s()
	}
}

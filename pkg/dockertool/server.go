package dockertool

import (
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
)

// lifetime is how long a test container lives at most, in seconds: longer than
// a test binary, which ends after 10 minutes. The clock runs inside the
// container and needs neither the test nor the Docker daemon: some containers
// ran for days although the daemon had been asked to stop them later.
var lifetime = 30 * 60 // a test makes it shorter

// inMemoryMB is the size of a data folder in memory. It counts as memory of the
// container.
const inMemoryMB = 1024

// server is an image that tests may start.
type server struct {
	command  []string // what the image runs by itself, and our options
	memoryMB int64    // above it the kernel ends the server, not somebody else's
}

// MongoDB may take half of the memory it sees for its cache, so it is told a
// size. Test data is small: what fills a test server is open databases, about
// 3 MB each with its indexes, so the big packages take turns on them (DatabaseWith).
// It keeps 0.3 MB for each dropped table until a checkpoint and then ten minutes more:
// tests that drop their databases filled 3 GB. So both come within seconds.
// It deletes nothing that is past its date: it looks once a minute, so a test would
// lose what it stored only now and then.
var servers = map[string]server{
	"mongo": {[]string{"docker-entrypoint.sh", "mongod", "--wiredTigerCacheSizeGB", "0.25", "--setParameter", "ttlMonitorEnabled=false",
		"--syncdelay", "5", "--wiredTigerEngineConfigString", "file_manager=(close_idle_time=2,close_scan_interval=1,close_handle_minimum=0)"}, 512},
	"redis": {[]string{"docker-entrypoint.sh", "redis-server"}, 128},
}

// bounded gives the options of a server its label, command and lifetime. A command that is
// there already holds more options for the server.
func bounded(opts *dockertest.RunOptions) (server, error) {
	s, known := servers[opts.Repository]
	if !known {
		return s, fmt.Errorf("%w: %s has no command and memory limit in pkg/dockertool/server.go", ErrRunContainer, opts.Repository)
	}
	opts.Labels = labels()
	// -k: a server that does not stop when asked is killed 10 s later.
	opts.Entrypoint = []string{"timeout", "-k", "10", strconv.Itoa(lifetime)}
	opts.Cmd = append(slices.Clone(s.command), opts.Cmd...)
	return s, nil
}

func hostConfig(s server, dataDirs []string) func(*docker.HostConfig) {
	return func(hc *docker.HostConfig) {
		hc.AutoRemove = true
		hc.Init = true // timeout could not kill the first process of the container
		hc.OomScoreAdj = firstToGo
		memory := s.memoryMB
		if os.Getenv("TEST_DATA_IN_MEMORY") == "1" {
			hc.Tmpfs = make(map[string]string, len(dataDirs))
			for _, dir := range dataDirs {
				hc.Tmpfs[dir] = fmt.Sprintf("rw,size=%dm", inMemoryMB) // a runaway test fails, it does not eat the machine
				memory += inMemoryMB
			}
		}
		hc.Memory = memory << 20
		hc.MemorySwap = hc.Memory // no swap on top
	}
}

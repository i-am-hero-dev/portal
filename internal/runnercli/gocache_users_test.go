package runnercli

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCacheUsers(t *testing.T) {
	t.Parallel()
	exe, cached := "/Volumes/x/go-build123/b001/exe/hub", "/cache/ab/"+strings.Repeat("ab", 32)+"-d/templ"
	at := func(clock string) string { return " Tue Dec 29 " + clock + " 2026 " }
	for name, c := range map[string]struct{ ps, want string }{
		"nothing":                       {"  1 0" + at("01:00:00") + "/sbin/launchd\n 21 1" + at("01:00:00") + "/usr/bin/vim go build\n 22 1" + at("01:00:00") + "/x/gopls serve", ""},
		"a test and its linker":         {" 20 1" + at("01:00:00") + "go test ./...\n 21 20" + at("01:05:00") + "/sdk/link -o x GOCACHE=/c/7", "20 go 01:00:00 , 21 link 01:05:00 /c/7"},
		"one digit of the day":          {" 20 1 Fri Jan  1 01:00:00 2027 go build", "20 go 01:00:00 "},
		"a program that is being built": {" 20 1" + at("01:00:00") + "go run ./cmd/hub", "20 go 01:00:00 "},
		"one that runs":                 {" 20 1" + at("01:00:00") + "go run ./cmd/hub\n 21 20" + at("01:01:00") + exe, ""},
		"a tool that runs":              {" 20 1" + at("01:00:00") + "go tool templ\n 21 20" + at("01:01:00") + cached + " generate", ""},
		"one runs, another is built":    {" 20 1" + at("01:00:00") + "go run ./a\n 21 20" + at("01:01:00") + exe + "\n 22 1" + at("03:00:00") + "go run ./b", "22 go 03:00:00 "},
		"the environment counts":        {" 20 1" + at("01:00:00") + "go env -w GOCACHE=/c/1 HOME=/h GOCACHE=/c/2", "20 go 01:00:00 /c/2"},
		"over several lines":            {" 20 1" + at("01:00:00") + "go build NOTE=a\nb c\n GOCACHE=/c/3 X=1\n 21 1" + at("01:00:00") + "/bin/zsh A=b\nGOCACHE=/c/4", "20 go 01:00:00 /c/3"},
		"a linter run by go tool":       {" 20 1" + at("01:00:00") + "go tool golangci-lint run\n 21 20" + at("01:01:00") + "/cache/ab/" + strings.Repeat("ab", 32) + "-d/golangci-lint run", "21 golangci-lint 01:01:00 "},
		"a linter run by go run":        {" 20 1" + at("01:00:00") + "go run x/staticcheck\n 21 20" + at("01:01:00") + "/t/go-build1/b001/exe/staticcheck ./...", "21 staticcheck 01:01:00 "},
		"a folder with a space":         {" 20 1" + at("01:00:00") + "compile -o x GOCACHE=/My Disk/c/builds/3 HOME=/h\n 21 1" + at("01:00:00") + "compile A=b GOCACHE=/My Disk/c/builds/30\n", "20 compile 01:00:00 /My Disk/c/builds/3, 21 compile 01:00:00 /My Disk/c/builds/30"},
		"another variable":              {" 20 1" + at("01:00:00") + "go build XGOCACHE=/c/1 GOCACHEPROG=/c/2", "20 go 01:00:00 "},
		"switched off":                  {" 20 1" + at("01:00:00") + "go build GOCACHE=off", "20 go 01:00:00 "},
	} {
		users, err := parseCacheUsers(c.ps)
		require.NoError(t, err, name)
		var got []string
		for _, u := range users {
			got = append(got, fmt.Sprintf("%s %s %s %s", u.pid, u.name, u.began.Format(time.TimeOnly), u.cache))
		}
		assert.Equal(t, c.want, strings.Join(got, ", "), name)
	}
}

func TestCacheUsers_AShellThatBecomesGo(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	began := r.now.Add(-time.Hour)
	r.write(r.was, 13*gb, 0)
	r.step(time.Minute) // the shell is no build yet
	first := r.current()
	r.build("20", began, "")
	r.step(time.Minute)
	entry := r.write(first, 13*gb, 0)
	require.Equal(t, "2", r.step(time.Minute).movedTo)
	r.write(r.current(), 13*gb, 0)
	third := r.current()
	require.Equal(t, "3", r.step(time.Minute).movedTo)
	r.step(time.Minute)
	assert.FileExists(t, entry, "it began its build there")
	r.wentAway(third, "it was seen long before that one")
}

// It was seen at the very moment the setting moved.
func TestCacheUser_AroundTheMove(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	before, after := &cacheFolder{Path: "/c/1", Until: at}, &cacheFolder{Path: "/c/2", Since: at}
	for name, c := range map[string]struct {
		began, seen time.Duration
		old, next   bool
	}{
		"long before":                  {-time.Hour, -time.Minute, true, false},
		"seen just before":             {-3 * time.Second, -time.Second, true, true},
		"in the second of the move":    {0, 0, true, true},
		"after":                        {time.Second, time.Second, false, true},
		"seen after, may have been so": {-time.Second, time.Minute, true, true},
	} {
		u := cacheUser{began: at.Add(c.began), seen: at.Add(c.seen)}
		assert.Equal(t, c.old, u.uses(before), name)
		assert.Equal(t, c.next, u.uses(after), name)
		u.reads = true
		assert.Equal(t, c.old, u.uses(before), "%s: a linter", name)
		assert.True(t, u.uses(after), "%s: a linter starts go commands at any time", name)
	}
	zone, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)
	twice, err := psTime("Oct 25 03:30:00 2026", zone)
	require.NoError(t, err)
	assert.Equal(t, "2026-10-25T00:30:00Z", twice.UTC().Format(time.RFC3339), "the first of the two")
}

func TestCacheUsers_ItsOwnFolder(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	entry := r.write(r.was, 13*gb, 0)
	r.step(0)
	r.build("20", r.now.Add(time.Hour), "GOCACHE="+r.was+"/") // long after the move
	r.build("21", r.now.Add(-time.Hour), "GOCACHE=/somewhere/else")
	r.step(2 * time.Hour)
	assert.FileExists(t, entry)
	delete(r.ps, "20")
	r.step(time.Minute)
	assert.NoFileExists(t, entry, "the other one has nothing here")
}

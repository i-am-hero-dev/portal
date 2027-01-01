package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGitVerb(t *testing.T) {
	for want, args := range map[string][]string{
		"clone":     {"clone", "--quiet", "/a/b"},
		"fetch":     {"-c", "protocol.file.allow=always", "-C", "/a/b", "fetch"},
		"--version": {"--version"},
		"":          nil,
	} {
		assert.Equal(t, want, gitVerb(args))
	}
}

func TestGitSaid(t *testing.T) {
	for name, c := range map[string][2]string{
		"nothing":                 {" \n", ""},
		"a long path":             {"fatal: could not create '/srv/data/runs/shop': No space left on device\n", "fatal: could not create '.../shop': No space left on device"},
		"two paths":               {"error: /a/b/c and /d/e/f differ", "error: .../c and .../f differ"},
		"spaces in quotes":        {"fatal: repository '/Volumes/Work Disk/a b/shop.git' does not exist", "fatal: repository '.../shop.git' does not exist"},
		"a quote in quotes":       {"fatal: repository '/Volumes/Al's Disk/a/my shop.git' does not exist", "fatal: repository '.../my shop.git' does not exist"},
		"double quotes":           {"error: open(\"/srv/My Data/objects/ab\"): Permission denied", "error: open(\".../ab\"): Permission denied"},
		"two in quotes":           {"fatal: '/a/b' and '/a b/c d/e/' '/f g/h/i'\nhint: '/j k/l/m'", "fatal: '/a/b' and '.../e' '.../i'\nhint: '.../m'"},
		"short, with a space":     {"fatal: cannot open '/tmp/my x'", "fatal: cannot open '/tmp/my x'"},
		"no path in quotes":       {"fatal: bad '/' and '//' and '/", "fatal: bad '/' and '//' and '/"},
		"a short path":            {"fatal: cannot open /tmp/x", "fatal: cannot open /tmp/x"},
		"an address":              {"fatal: unable to access 'https://example.com/acme/shop.git/': timed out", "fatal: unable to access 'https://example.com/acme/shop.git/': timed out"},
		"the failure comes first": {"warning: slow disk\nfatal: early EOF\nmore", "fatal: early EOF\nmore\nwarning: slow disk"},
		"the cause, then its end": {"error: RPC failed\nfatal: the remote end hung up", "error: RPC failed\nfatal: the remote end hung up"},
		"no mark":                 {"it is not fatal: go on", "it is not fatal: go on"},
	} {
		assert.Equal(t, c[1], gitSaid(c[0]), name)
	}
}

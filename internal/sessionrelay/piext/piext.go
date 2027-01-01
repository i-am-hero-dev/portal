// Package piext holds the Pi extension that connects Pi sessions to the
// iamhero runner. `iamhero pi install` writes it into Pi's global
// extensions folder; the runner side is in package sessionrelay.
package piext

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"strconv"
)

// Source is the extension file as embedded: its first line is the marker
// without a checksum. Install writes Rendered(), not Source.
//
//go:embed iamhero.ts
var Source []byte

// markerPrefix starts the first line of every file this package wrote.
const markerPrefix = "// iamhero-pi-extension version "

// State says what is at the extension path.
type State int

const (
	// Missing: no file there.
	Missing State = iota
	// Foreign: a file that is not ours (no marker line).
	Foreign
	// Modified: ours by the marker, but the body no longer matches its checksum.
	Modified
	// Current: ours, untouched, same version as this binary.
	Current
	// Older: ours, untouched, written by another version of the binary.
	Older
)

// Version is the extension version this binary carries.
func Version() int { return parseVersion(firstLine(Source)) }

// Rendered is the file to install: the marker line with a sha256 of the
// body (everything after that line), so a later edit can be told apart
// from an older version of ours.
func Rendered() []byte {
	body := bodyOf(Source)
	line := markerPrefix + strconv.Itoa(Version()) + " sha256:" + sum(body) + "\n"
	return append([]byte(line), body...)
}

// Inspect classifies the installed bytes (nil = missing) and returns the
// version written in the marker, 0 when there is none.
func Inspect(b []byte) (state State, version int) {
	if b == nil {
		return Missing, 0
	}
	first := firstLine(b)
	if !bytes.HasPrefix([]byte(first), []byte(markerPrefix)) {
		return Foreign, 0
	}
	v := parseVersion(first)
	var want string
	if i := bytes.Index([]byte(first), []byte(" sha256:")); i >= 0 {
		want = first[i+len(" sha256:"):]
	}
	if want == "" || want != sum(bodyOf(b)) {
		return Modified, v
	}
	if v == Version() && bytes.Equal(b, Rendered()) {
		return Current, v
	}
	return Older, v
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func bodyOf(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[i+1:]
	}
	return nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func parseVersion(line string) int {
	rest := line[min(len(markerPrefix), len(line)):]
	if i := bytes.IndexByte([]byte(rest), ' '); i >= 0 {
		rest = rest[:i]
	}
	v, err := strconv.Atoi(rest)
	if err != nil {
		return 0
	}
	return v
}

package runnercli

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits"
)

func writeClaudeJSON(t *testing.T, dir, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(body), 0o600))
}

// A profile at 40% weekly and 70% 5-hour: both numbers, both reset times and
// the time Claude Code measured them (not the time of the read) come out; the
// account id in the same file is not part of the result.
func TestReadCachedLimits_BothWindows(t *testing.T) {
	dir := t.TempDir()
	writeClaudeJSON(t, dir, `{"oauthAccount":{"emailAddress":"x@y.z"},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"accountUuid":"secret-uuid",
	 "utilization":{"five_hour":{"utilization":70,"resets_at":"2026-12-18T15:00:00+00:00"},
	 "seven_day":{"utilization":40,"utilization_precise":40.5,"resets_at":"2026-12-21T22:00:00+00:00"}}}}`)
	l := ReadCachedLimits(dir, "")
	require.NotNil(t, l.Weekly.Used)
	require.InDelta(t, 40.5, *l.Weekly.Used, 0.001)
	require.InDelta(t, 70, *l.FiveHour.Used, 0.001)
	require.Equal(t, time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC), *l.Weekly.ResetsAt)
	require.Equal(t, time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), *l.FiveHour.ResetsAt)
	require.Equal(t, time.UnixMilli(1766000000000).UTC(), l.Weekly.At)
	require.Equal(t, claudelimits.SourceCache, l.Source)
	require.Empty(t, l.Reason)
}

// The 5-hour window is often absent: it is unknown, not 0.
func TestReadCachedLimits_AbsentWindowIsUnknown(t *testing.T) {
	dir := t.TempDir()
	writeClaudeJSON(t, dir, `{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"utilization":{"five_hour":null,"seven_day":{"utilization":47,"resets_at":"2026-12-21T22:00:00+00:00"}}}}`)
	l := ReadCachedLimits(dir, "")
	require.False(t, l.FiveHour.Known())
	require.Nil(t, l.FiveHour.Used)
	require.True(t, l.Weekly.Known())
}

// A source that fails is a reason, never numbers.
func TestReadCachedLimits_Failures(t *testing.T) {
	tests := []struct{ name, file, reason string }{
		{"no file: not signed in", "", claudelimits.ReasonNotSignedIn},
		{"unreadable json", `{not json`, claudelimits.ReasonUnavailable},
		{"no account, no cache", `{}`, claudelimits.ReasonNotSignedIn},
		{"signed in, nothing fetched yet", `{"oauthAccount":{"x":1}}`, claudelimits.ReasonNotMeasured},
		{"cache with no windows", `{"oauthAccount":{"x":1},"cachedUsageUtilization":{"fetchedAtMs":1,"utilization":{}}}`, claudelimits.ReasonNotMeasured},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.file != "" {
				writeClaudeJSON(t, dir, tt.file)
			}
			l := ReadCachedLimits(dir, "")
			require.Equal(t, tt.reason, l.Reason)
			require.False(t, l.Weekly.Known())
			require.False(t, l.FiveHour.Known())
		})
	}
	l := ReadCachedLimits(filepath.Join(t.TempDir(), "gone"), "")
	require.Equal(t, claudelimits.ReasonNoFolder, l.Reason)
}

// The default folder keeps its file next to it (~/.claude.json).
func TestReadCachedLimits_DefaultFolderUsesHomeFile(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(home, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"utilization":{"seven_day":{"utilization":12}}}}`), 0o600))
	l := ReadCachedLimits(filepath.Join(home, ".claude"), home)
	require.True(t, l.Weekly.Known())
}

// The file is read at most once a minute.
func TestLimitsReader_ReadsOncePerMinute(t *testing.T) {
	dir := t.TempDir()
	writeClaudeJSON(t, dir, `{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"utilization":{"seven_day":{"utilization":10}}}}`)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	r := NewLimitsReader()
	r.now = func() time.Time { return now }
	require.InDelta(t, 10, *r.For(dir, "").Weekly.Used, 0.001)
	writeClaudeJSON(t, dir, `{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"utilization":{"seven_day":{"utilization":20}}}}`)
	require.InDelta(t, 10, *r.For(dir, "").Weekly.Used, 0.001, "still the cached read")
	now = now.Add(61 * time.Second)
	require.InDelta(t, 20, *r.For(dir, "").Weekly.Used, 0.001)
}

// The hello carries each existing profile's limits, read from its own folder.
func TestProfileReader_StatusCarriesLimits(t *testing.T) {
	home := t.TempDir()
	def := filepath.Join(home, ".claude")
	require.NoError(t, os.MkdirAll(def, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":1766000000000,"utilization":{"seven_day":{"utilization":47}}}}`), 0o600))
	r := &ProfileReader{auth: (&fakeAuth{}).run, now: time.Now, cache: map[string]cachedAccount{}, limits: NewLimitsReader()}
	st := r.Status(t.Context(), &Config{}, func(string) string { return "" }, home)
	require.Len(t, st, 1)
	require.NotNil(t, st[0].Limits)
	require.InDelta(t, 47, *st[0].Limits.Weekly.Used, 0.001)
}

// The default folder holds a small stub (no account, no cache), the real
// login is in ~/.claude.json: the stub must not hide it, and a cache that
// is hours old is read with its own measuring time, so it shows as stale.
func TestReadCachedLimits_StubInDefaultFolderDoesNotHideTheHomeFile(t *testing.T) {
	home := t.TempDir()
	def := filepath.Join(home, ".claude")
	require.NoError(t, os.Mkdir(def, 0o700))
	writeClaudeJSON(t, def, `{"firstStartTime":"2026-12-01T00:00:00Z","machineID":"m","userID":"u"}`)
	fetched := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude.json"), []byte(
		`{"oauthAccount":{"emailAddress":"x@y.z"},"cachedUsageUtilization":{"fetchedAtMs":`+
			strconv.FormatInt(fetched.UnixMilli(), 10)+
			`,"utilization":{"five_hour":null,"seven_day":{"utilization":47,"resets_at":"2026-12-22T00:00:00+00:00"}}}}`), 0o600))

	l := ReadCachedLimits(def, home)
	require.Empty(t, l.Reason)
	require.Equal(t, claudelimits.SourceCache, l.Source)
	require.InDelta(t, 47, *l.Weekly.Used, 0.001)
	require.Equal(t, fetched, l.Weekly.At, "the time Claude Code measured it, not the time of the read")
	require.False(t, claudelimits.StaleAt(l.Weekly.At, fetched.Add(30*time.Minute)))
	require.True(t, claudelimits.StaleAt(l.Weekly.At, fetched.Add(7*time.Hour)), "7 hours old is stale")
}

// Which candidate wins when neither has numbers: signed in beats a stub, and
// a file that cannot be read never beats a readable one.
func TestReadCachedLimits_DefaultFolderPrefersTheFileThatSaysMore(t *testing.T) {
	tests := []struct{ name, inFolder, inHome, reason string }{
		{"stub then signed in, nothing measured", `{}`, `{"oauthAccount":{"x":1}}`, claudelimits.ReasonNotMeasured},
		{"signed in in the folder, stub at home", `{"oauthAccount":{"x":1}}`, `{}`, claudelimits.ReasonNotMeasured},
		{"two stubs", `{}`, `{}`, claudelimits.ReasonNotSignedIn},
		{"broken folder file, stub at home", `{not json`, `{}`, claudelimits.ReasonNotSignedIn},
		{"broken in both", `{not json`, `{not json`, claudelimits.ReasonUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			def := filepath.Join(home, ".claude")
			require.NoError(t, os.Mkdir(def, 0o700))
			writeClaudeJSON(t, def, tt.inFolder)
			require.NoError(t, os.WriteFile(filepath.Join(home, ".claude.json"), []byte(tt.inHome), 0o600))
			require.Equal(t, tt.reason, ReadCachedLimits(def, home).Reason)
		})
	}
}

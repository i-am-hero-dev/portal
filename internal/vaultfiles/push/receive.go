package push

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/time/rate"
)

// Limits of the receiving side.
const (
	// DefaultMaxMirrorBytes caps one mirror folder.
	DefaultMaxMirrorBytes = 2 << 30
	maxManifestBytes      = 8 << 20
	maxManifestFiles      = 50000
	trashKeep             = 14 * 24 * time.Hour
)

// Receiver is the vault host's side of a mirror: it takes files from a paired
// source machine and writes them into one folder of the vault. The source is
// the only writer of that folder, so there is nothing to merge: whatever the
// source says replaces what is here. Everything a request names is checked
// twice, by name (guardPath) and by os.Root, which cannot leave the folder.
type Receiver struct {
	Root           string // the vault directory
	Store          *Store
	Log            *zap.Logger
	Now            func() time.Time
	MaxMirrorBytes int64 // 0 means DefaultMaxMirrorBytes

	enrollLimit *rate.Limiter
	mu          sync.Mutex
	limits      map[string]*rate.Limiter // per target folder
}

// Register adds the /push/* routes to mux.
func (r *Receiver) Register(mux *http.ServeMux) {
	r.enrollLimit = rate.NewLimiter(rate.Every(time.Second), 10)
	r.limits = map[string]*rate.Limiter{}
	mux.HandleFunc("POST /push/enroll", r.enroll)
	mux.HandleFunc("POST /push/manifest", r.auth(r.manifest))
	mux.HandleFunc("PUT /push/file/{path...}", r.auth(r.put))
	mux.HandleFunc("DELETE /push/file/{path...}", r.auth(r.remove))
}

func (r *Receiver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Receiver) maxMirror() int64 {
	if r.MaxMirrorBytes > 0 {
		return r.MaxMirrorBytes
	}
	return DefaultMaxMirrorBytes
}

// auth finds the target folder of the X-Push-Token and rate-limits it. An
// unknown token is a plain 401: nothing says whether a folder exists.
func (r *Receiver) auth(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		target, ok := r.Store.Target(req.Header.Get("X-Push-Token"))
		if !ok {
			http.Error(w, "push token is not valid", http.StatusUnauthorized)
			return
		}
		if !r.limiter(target).Allow() {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next(w, req, target)
	}
}

func (r *Receiver) limiter(target string) *rate.Limiter {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.limits[target]
	if l == nil {
		l = rate.NewLimiter(50, 200)
		r.limits[target] = l
	}
	return l
}

// enroll trades a pairing code for a push token. Guesses are slowed by a
// global limit; the code is 128 random bits and lives 15 minutes anyway.
func (r *Receiver) enroll(w http.ResponseWriter, req *http.Request) {
	if !r.enrollLimit.Allow() {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	token, target, err := r.Store.Exchange(strings.TrimSpace(in.Code), r.now())
	if errors.Is(err, ErrBadCode) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		r.Log.Error("push enroll", zap.Error(err))
		http.Error(w, "enroll failed", http.StatusInternalServerError)
		return
	}
	r.Log.Info("push source paired", zap.String("target", target))
	writeJSON(w, EnrollReply{Token: token, Target: target, MaxFileBytes: DefaultMaxFileBytes})
}

// manifest answers which files the source must upload and which the host
// has that the source does not. The host's own folder is read and hashed
// here, so the answer reflects the disk, not a remembered state.
func (r *Receiver) manifest(w http.ResponseWriter, req *http.Request, target string) {
	var in ManifestRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxManifestBytes)).Decode(&in); err != nil || len(in.Files) > maxManifestFiles {
		http.Error(w, "bad manifest", http.StatusBadRequest)
		return
	}
	local := Manifest{}
	for _, e := range in.Files {
		if guardPath(e.Path) != nil || len(e.SHA256) != 64 {
			http.Error(w, "bad manifest entry "+e.Path, http.StatusBadRequest)
			return
		}
		local[e.Path] = e
	}
	dir := filepath.Join(r.Root, target)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		r.Log.Error("push target folder", zap.String("target", target), zap.Error(err))
		http.Error(w, "target folder is not writable", http.StatusInternalServerError)
		return
	}
	remote, _, err := Scan(dir, Filter{Everything: true, MaxFileBytes: 1 << 62})
	if err != nil {
		r.Log.Error("push scan", zap.String("target", target), zap.Error(err))
		http.Error(w, "scan failed", http.StatusInternalServerError)
		return
	}
	r.purgeTrash(target)
	writeJSON(w, Diff(local, remote))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v) //nolint:errcheck // the client went away; nothing to do
}

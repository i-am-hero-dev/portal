package vaultfiles

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"time"
)

var b64 = base64.RawURLEncoding

// sessions makes and checks viewing sessions: b64(path).exp.b64(mac), mac =
// HMAC(key, path|ip|exp). Stateless and not counted, so a video player can
// send as many Range requests as it likes for two hours, from the IP that
// opened the link, for that one file only.
type sessions struct{ key []byte }

func (s sessions) mac(path, ip string, exp int64) []byte {
	m := hmac.New(sha256.New, s.key)
	_, _ = m.Write([]byte(path + "\x00" + ip + "\x00" + strconv.FormatInt(exp, 10))) // hash.Hash.Write never fails
	return m.Sum(nil)
}

// make returns the session string for path opened from ip.
func (s sessions) make(path, ip string, now time.Time) string {
	return s.makeUntil(path, ip, now.Add(sessionTTL).Unix())
}

// makeUntil returns a session ending at exp (unix seconds). Wikilink
// sessions use the opening session's exp, so following links never extends
// how long anything stays open.
func (s sessions) makeUntil(path, ip string, exp int64) string {
	return b64.EncodeToString([]byte(path)) + "." + strconv.FormatInt(exp, 10) + "." + b64.EncodeToString(s.mac(path, ip, exp))
}

// check returns the scope and exp of a valid session for ip, or false.
func (s sessions) check(sess, ip string, now time.Time) (scope string, exp int64, ok bool) {
	parts := strings.Split(sess, ".")
	if len(parts) != 3 {
		return "", 0, false
	}
	rawPath, err1 := b64.DecodeString(parts[0])
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	mac, err3 := b64.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || now.Unix() >= exp {
		return "", 0, false
	}
	if !hmac.Equal(mac, s.mac(string(rawPath), ip, exp)) {
		return "", 0, false
	}
	return string(rawPath), exp, true
}

// spent remembers used link ids until they expire (links live 10 min, so
// the set stays small). In memory: a restart forgets them, which is fine
// because a link is still bound to its exp and to this vault.
type spent struct {
	mu  sync.Mutex
	ids map[string]time.Time
}

// use marks jti used; false when it already was.
func (s *spent) use(jti string, exp, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids == nil {
		s.ids = map[string]time.Time{}
	}
	for id, e := range s.ids { // sweep: cheap, the set is tiny
		if !now.Before(e) {
			delete(s.ids, id)
		}
	}
	if _, ok := s.ids[jti]; ok {
		return false
	}
	s.ids[jti] = exp
	return true
}

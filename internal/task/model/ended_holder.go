package model

import "time"

// EndedHolder says which claims go with an agent session that is over.
type EndedHolder struct {
	// SessionID: claims held as "<any token>#<session id>" by the same person.
	// A client that names its session itself (Codex, Pi) holds them so.
	SessionID string
	// Processes are the actor ids of claude processes that ended.
	Processes []string
	// At is when the session with SessionID was closed. A claim held by the id that
	// was taken or renewed since then is of the session that was opened again.
	At time.Time
}

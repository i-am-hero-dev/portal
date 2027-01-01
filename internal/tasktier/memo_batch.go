package tasktier

import "go.mongodb.org/mongo-driver/v2/bson"

// What Service.Prime loads for a list render, kept in the RenderMemo: the
// projects' tier rows and file-cache rows, and the user's own set. A nil
// pointer in the maps means "looked, there is none".

// Row is the remembered tier row of a project (nil = it has none).
func (m *RenderMemo) Row(projectID bson.ObjectID) (*ProjectRow, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[projectID]
	return r, ok
}

// SetRow remembers the tier row of a project (nil = it has none).
func (m *RenderMemo) SetRow(projectID bson.ObjectID, row *ProjectRow) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[projectID] = row
}

// Read is the remembered file-cache row of a project (nil = it has none).
func (m *RenderMemo) Read(projectID bson.ObjectID) (*RepoRead, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reads[projectID]
	return r, ok
}

// SetRead remembers the file-cache row of a project (nil = it has none).
func (m *RenderMemo) SetRead(projectID bson.ObjectID, row *RepoRead) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads[projectID] = row
}

// User is the remembered own set of the user.
func (m *RenderMemo) User() (Set, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.user, m.user != nil
}

// SetUser remembers the own set of the user.
func (m *RenderMemo) SetUser(set Set) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.user = set
}

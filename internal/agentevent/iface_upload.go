package agentevent

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// ErrUploadNotFound is returned by UploadStorage.FindUpload.
var ErrUploadNotFound = errors.New("transcript upload not found")

// UploadStorage keeps the transcript bodies that are accepted but not yet
// cleaned (see model.TranscriptUpload).
type UploadStorage interface {
	// PutUpload stores u as a new upload of its session, next to any older one,
	// and sets u.Version to its version.
	PutUpload(ctx context.Context, u *model.TranscriptUpload) error
	// FindUpload returns the upload of the session with that version;
	// ErrUploadNotFound when none.
	FindUpload(ctx context.Context, sessionID string, version bson.ObjectID) (*model.TranscriptUpload, error)
	// DeleteUpload removes the upload of the session with that version.
	DeleteUpload(ctx context.Context, sessionID string, version bson.ObjectID) error
}

// TranscriptJob names one upload to clean.
type TranscriptJob struct {
	TenantID  string
	OwnerID   string // whose session it is; "" = the tenant's person
	SessionID string
	Version   bson.ObjectID
}

// TranscriptJobs starts the cleaning of an upload outside the request (a
// Temporal workflow on the waiter). The upload is stored before Start is
// called, so a failed Start loses nothing but time: the caller reports the
// failure and the hook sends the transcript again at its next Stop.
type TranscriptJobs interface {
	Start(ctx context.Context, job TranscriptJob) error
}

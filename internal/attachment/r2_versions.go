package attachment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/minio/minio-go/v7"
)

// ErrChanged: the object is not the one any more that PutIf was to replace.
var ErrChanged = errors.New("the object was changed meanwhile")

// GetTagged reads one object with the tag that PutIf takes. Both are empty when there is
// no such object.
func (r *R2) GetTagged(ctx context.Context, key string) (data []byte, tag string, err error) {
	obj, err := r.client.GetObject(ctx, r.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, "", fmt.Errorf("r2 get: %w", err)
	}
	defer func() { _ = obj.Close() }() //nolint:errcheck // read-only object stream
	data, err = io.ReadAll(io.LimitReader(obj, MaxSize+1))
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("r2 read: %w", err)
	}
	info, err := obj.Stat() // of the answer that was read
	if err != nil {
		return nil, "", fmt.Errorf("r2 stat: %w", err)
	}
	if info.ETag == "" {
		return nil, "", errors.New("r2 read: the object has no tag")
	}
	return data, info.ETag, nil
}

// PutIf uploads one object only while the stored one still has tag, or while there is none
// when tag is empty. Else it is ErrChanged and nothing is written.
func (r *R2) PutIf(ctx context.Context, key, contentType string, data []byte, tag string) error {
	opts := minio.PutObjectOptions{ContentType: contentType}
	if tag == "" {
		opts.SetMatchETagExcept("*")
	} else {
		opts.SetMatchETag(tag)
	}
	_, err := r.client.PutObject(ctx, r.bucket, key, bytes.NewReader(data), int64(len(data)), opts)
	switch minio.ToErrorResponse(err).StatusCode {
	case http.StatusPreconditionFailed, http.StatusConflict:
		return ErrChanged
	}
	if err != nil {
		return fmt.Errorf("r2 put: %w", err)
	}
	return nil
}

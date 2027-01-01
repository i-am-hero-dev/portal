// Package attachment — r2.go keeps attachment bytes in Cloudflare R2
// (S3 API). The bucket is private: the app checks the tenant, then
// redirects the browser to a short-lived presigned GET.
package attachment

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Blobs stores attachment bytes outside MongoDB.
type Blobs interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	Delete(ctx context.Context, key string) error
	// URL is a short-lived link to the object: shown inline (images) or
	// downloaded (text and documents).
	URL(ctx context.Context, key, name string, inline bool) (string, error)
	// Get reads the object (text previews).
	Get(ctx context.Context, key string) ([]byte, error)
}

// presignTTL is how long a read link stays valid.
const presignTTL = 5 * time.Minute

// R2 implements Blobs on an R2 bucket.
type R2 struct {
	client *minio.Client
	bucket string
}

var _ Blobs = (*R2)(nil)

// NewR2 connects to R2. endpoint is https://<account>.r2.cloudflarestorage.com
// (a trailing /bucket path is ignored; the bucket is passed separately).
func NewR2(endpoint, bucket, keyID, secret string) (*R2, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("r2 endpoint must be a URL like https://<account>.r2.cloudflarestorage.com")
	}
	c, err := minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(keyID, secret, ""),
		Secure: u.Scheme != "http",
		Region: "auto",
	})
	if err != nil {
		return nil, fmt.Errorf("r2 client: %w", err)
	}
	return &R2{client: c, bucket: strings.Trim(bucket, "/")}, nil
}

// Put uploads one object.
func (r *R2) Put(ctx context.Context, key, contentType string, data []byte) error {
	_, err := r.client.PutObject(ctx, r.bucket, key, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return fmt.Errorf("r2 put: %w", err)
	}
	return nil
}

// Delete removes one object.
func (r *R2) Delete(ctx context.Context, key string) error {
	if err := r.client.RemoveObject(ctx, r.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("r2 delete: %w", err)
	}
	return nil
}

// URL presigns a GET: inline for images, as a download for the rest.
func (r *R2) URL(ctx context.Context, key, name string, inline bool) (string, error) {
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	q := url.Values{}
	q.Set("response-content-disposition", fmt.Sprintf(`%s; filename="%s"`, disp, strings.ReplaceAll(name, `"`, "")))
	q.Set("response-cache-control", "private, max-age=300")
	u, err := r.client.PresignedGetObject(ctx, r.bucket, key, presignTTL, q)
	if err != nil {
		return "", fmt.Errorf("r2 presign: %w", err)
	}
	return u.String(), nil
}

// Get reads one object; previews are small text files (MaxSize at most).
func (r *R2) Get(ctx context.Context, key string) ([]byte, error) {
	return r.GetUpTo(ctx, key, MaxSize+1)
}

// GetUpTo reads one object and at most limit bytes of it. Task pages
// (internal/page) are larger than an attachment, so they pass their own cap.
func (r *R2) GetUpTo(ctx context.Context, key string, limit int64) ([]byte, error) {
	obj, err := r.client.GetObject(ctx, r.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("r2 get: %w", err)
	}
	defer func() { _ = obj.Close() }() //nolint:errcheck // read-only object stream
	data, err := io.ReadAll(io.LimitReader(obj, limit))
	if err != nil {
		return nil, fmt.Errorf("r2 read: %w", err)
	}
	return data, nil
}

// UploadURL signs a PUT for a single staging object and the declared length.
func (r *R2) UploadURL(ctx context.Context, key string, size int, ttl time.Duration) (string, error) {
	header := http.Header{"Content-Length": []string{strconv.Itoa(size)}}
	u, err := r.client.PresignHeader(ctx, http.MethodPut, r.bucket, key, ttl, nil, header)
	if err != nil {
		return "", fmt.Errorf("r2 upload presign: %w", err)
	}
	return u.String(), nil
}

func (r *R2) ObjectSize(ctx context.Context, key string) (int64, error) {
	obj, err := r.client.StatObject(ctx, r.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, fmt.Errorf("r2 stat staged attachment: %w", err)
	}
	return obj.Size, nil
}

// URL returns a short-lived external link for an R2-stored attachment, or
// "" when the bytes are in MongoDB (served by the app itself).
func (s *Service) URL(ctx context.Context, a *Attachment) (string, error) {
	if a.Key == "" || s.blobs == nil {
		return "", nil
	}
	return s.blobs.URL(ctx, a.Key, a.Name, a.Kind() == KindImage)
}

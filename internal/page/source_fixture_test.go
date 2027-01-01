package page

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
)

// pagesBySlug is a source that looks these pages up and has no bytes declared.
func pagesBySlug(t *testing.T, pages ...*Page) *MockSource {
	t.Helper()
	src := NewMockSource(t)
	src.EXPECT().BySlug(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, slug string) (*Page, error) {
		for _, p := range pages {
			if p.Slug == slug {
				return p, nil
			}
		}
		return nil, ErrNotFound
	}).Maybe()
	return src
}

// serving is a source of these pages, each with payloadHTML as its bytes.
func serving(t *testing.T, pages ...*Page) *MockSource {
	t.Helper()
	src := pagesBySlug(t, pages...)
	src.EXPECT().Bytes(mock.Anything, mock.Anything).Return([]byte(payloadHTML), nil).Maybe()
	return src
}

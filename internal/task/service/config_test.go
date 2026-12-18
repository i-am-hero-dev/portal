package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
)

func TestConfig_Validate_MissingStorage(t *testing.T) {
	cfg := Config{
		ProjectStorage: &mockProjectStorage{},
		Publisher:      &mockPublisher{},
		AuditService:   audit.NewNoOpService(),
		Logger:         zap.NewNop(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Storage is required")
}

func TestConfig_Validate_MissingPublisher(t *testing.T) {
	cfg := Config{
		Storage:        &mockStorage{},
		ProjectStorage: &mockProjectStorage{},
		AuditService:   audit.NewNoOpService(),
		Logger:         zap.NewNop(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Publisher is required")
}

func TestConfig_Validate_MissingLogger(t *testing.T) {
	cfg := Config{
		Storage:        &mockStorage{},
		ProjectStorage: &mockProjectStorage{},
		Publisher:      &mockPublisher{},
		AuditService:   audit.NewNoOpService(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Logger is required")
}

func TestCommentConfig_Validate_MissingStorage(t *testing.T) {
	cfg := CommentConfig{
		TaskStorage: &mockStorage{},
		Publisher:   &mockPublisher{},
		Logger:      zap.NewNop(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Storage is required")
}

func TestCommentConfig_Validate_MissingTaskStorage(t *testing.T) {
	cfg := CommentConfig{
		Storage:   &mockCommentStorage{},
		Publisher: &mockPublisher{},
		Logger:    zap.NewNop(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "TaskStorage is required")
}

func TestCommentConfig_Validate_MissingPublisher(t *testing.T) {
	cfg := CommentConfig{
		Storage:     &mockCommentStorage{},
		TaskStorage: &mockStorage{},
		Logger:      zap.NewNop(),
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Publisher is required")
}

func TestCommentConfig_Validate_MissingLogger(t *testing.T) {
	cfg := CommentConfig{
		Storage:     &mockCommentStorage{},
		TaskStorage: &mockStorage{},
		Publisher:   &mockPublisher{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Logger is required")
}

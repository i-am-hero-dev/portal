// Package model provides event domain data structures.
package model

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"iamhero.dev/pkg/utc"
)

// Event represents a domain event envelope.
type Event struct {
	EventID   string          `json:"eventID"`
	EventType string          `json:"eventType"`
	TenantID  string          `json:"tenantID"`
	Timestamp time.Time       `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
	Meta      Meta            `json:"meta"`
}

// Meta holds event metadata.
type Meta struct {
	Source        string   `json:"source"`
	CorrelationID string   `json:"correlationID"`
	TaskPanels    []string `json:"taskPanels,omitempty"`
	// Actor is the person whose request published the event, "" for GitHub and other
	// work of nobody. A consumer outside the request (the QA round of an epic) runs its
	// work on that person's computer.
	Actor string `json:"actor,omitempty"`
}

// NewEvent creates a new Event with auto-generated EventID, Timestamp, and CorrelationID.
// eventType and tenantID are required and must not be empty.
func NewEvent(eventType, tenantID, source string, data any) (*Event, error) {
	if eventType == "" {
		return nil, fmt.Errorf("event type is required")
	}
	if tenantID == "" {
		return nil, fmt.Errorf("tenant ID is required")
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("marshal event data: %w", err)
	}

	return &Event{
		EventID:   uuid.New().String(),
		EventType: eventType,
		TenantID:  tenantID,
		Timestamp: utc.Now(),
		Data:      raw,
		Meta: Meta{
			Source:        source,
			CorrelationID: uuid.New().String(),
		},
	}, nil
}

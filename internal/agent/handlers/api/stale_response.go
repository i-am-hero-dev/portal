// Package api — stale_response.go provides typed response structs for
// stale task API endpoints. JSON field names use camelCase.
package api

import "time"

// StaleTaskResponse represents a single stale task in API responses.
type StaleTaskResponse struct {
	TaskKey             string    `json:"taskKey"`
	Title               string    `json:"title"`
	Status              string    `json:"status"`
	DaysSinceLastChange int       `json:"daysSinceLastChange"`
	StaleAt             time.Time `json:"staleAt"`
	Link                string    `json:"link"`
}

// StaleListResponse is returned by GET /api/v1/agent/stale.
type StaleListResponse struct {
	Tasks      []StaleTaskResponse `json:"tasks"`
	TotalCount int                 `json:"totalCount"`
}

// StaleCountResponse is returned by GET /api/v1/agent/stale/count.
type StaleCountResponse struct {
	Count int `json:"count"`
}

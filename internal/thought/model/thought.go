// Package model provides thought domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ThoughtStatus represents the lifecycle stage of a thought.
// Thoughts progress forward only: raw -> sprouting -> crystallized.
type ThoughtStatus string

const (
	StatusRaw          ThoughtStatus = "raw"
	StatusSprouting    ThoughtStatus = "sprouting"
	StatusCrystallized ThoughtStatus = "crystallized"
)

// allStatuses is the canonical ordered list of valid thought statuses.
var allStatuses = []ThoughtStatus{StatusRaw, StatusSprouting, StatusCrystallized}

// validStatuses is derived from allStatuses so the two can never diverge.
var validStatuses = func() map[ThoughtStatus]bool {
	m := make(map[ThoughtStatus]bool, len(allStatuses))
	for _, s := range allStatuses {
		m[s] = true
	}
	return m
}()

// IsValidStatus reports whether s is a recognised thought status.
func IsValidStatus(s ThoughtStatus) bool { return validStatuses[s] }

// validTransitions defines which status transitions are allowed.
// Thoughts can only move forward in their lifecycle.
var validTransitions = map[ThoughtStatus]map[ThoughtStatus]bool{
	StatusRaw:       {StatusSprouting: true, StatusCrystallized: true},
	StatusSprouting: {StatusCrystallized: true},
}

// IsValidTransition reports whether moving from `from` to `to` is allowed.
func IsValidTransition(from, to ThoughtStatus) bool {
	targets, ok := validTransitions[from]
	if !ok {
		return false
	}
	return targets[to]
}

// TagNotice marks a thought the system wrote for the owner to read (the daily
// task review digest). It is not a captured idea: the inbox triage skips it and
// agents do not see it, list it or process it, so a session cannot turn the
// digest into tasks or throw it away.
const TagNotice = "system-notice"

// IsNotice reports whether the thought is a notice for the owner.
func (t *Thought) IsNotice() bool {
	for _, tag := range t.Tags {
		if tag == TagNotice {
			return true
		}
	}
	return false
}

// ThoughtSource represents where a thought was captured from.
type ThoughtSource string

const (
	SourceChat     ThoughtSource = "chat"
	SourceTelegram ThoughtSource = "telegram"
	SourceWeb      ThoughtSource = "web"
	// SourceAPI, SourceMCP and SourceWebhook are inbox captures from scripts,
	// AI agents and inbound webhooks.
	SourceAPI     ThoughtSource = "api"
	SourceMCP     ThoughtSource = "mcp"
	SourceWebhook ThoughtSource = "webhook"
)

// allSources is the canonical ordered list of valid thought sources.
var allSources = []ThoughtSource{SourceChat, SourceTelegram, SourceWeb, SourceAPI, SourceMCP, SourceWebhook}

// validSources is derived from allSources so the two can never diverge.
var validSources = func() map[ThoughtSource]bool {
	m := make(map[ThoughtSource]bool, len(allSources))
	for _, s := range allSources {
		m[s] = true
	}
	return m
}()

// IsValidSource reports whether s is a recognised thought source.
func IsValidSource(s ThoughtSource) bool { return validSources[s] }

// Thought represents a captured idea that can evolve into a task.
// Stored in MongoDB (source of truth) and synced to Neo4j as ThoughtNode.
type Thought struct {
	ID       bson.ObjectID `bson:"_id,omitempty"                    json:"id"`
	TenantID string        `bson:"tenantID"                         json:"tenantID"`
	// ProjectID is the zero ObjectID for inbox captures that belong to no
	// project yet (GTD inbox); processing assigns the task a project.
	ProjectID          bson.ObjectID `bson:"projectID"                        json:"projectID"`
	Content            string        `bson:"content"                          json:"content"`
	Status             ThoughtStatus `bson:"status"                           json:"status"`
	Source             ThoughtSource `bson:"source"                           json:"source"`
	CrystallizedTaskID string        `bson:"crystallizedTaskID,omitempty"     json:"crystallizedTaskID,omitempty"`
	Tags               []string      `bson:"tags,omitempty"                   json:"tags,omitempty"`
	// Triage is the inbox triage's suggestion (HERO-315); nil until the
	// waiter made one, and cleared when the text is edited.
	Triage *Triage `bson:"triage,omitempty" json:"triage,omitempty"`
	CreatedAt          time.Time     `bson:"createdAt"                        json:"createdAt"`
	UpdatedAt          time.Time     `bson:"updatedAt"                        json:"updatedAt"`
	DeletedAt          *time.Time    `bson:"deletedAt,omitempty"              json:"deletedAt,omitempty"`
}

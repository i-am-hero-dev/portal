package storage

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// activityCollection has one document per session and hour with the number of
// its events in each minute. The sessions page draws its strips from it: a busy
// week has tens of thousands of events, too many to read for a page.
const activityCollection = "agent_session_activity"

const (
	fieldHour    = "hour"
	fieldMinutes = "minutes"
	// activityKept is longer than the strip, so its length can change freely.
	activityKept = 48 * time.Hour
)

type activityHour struct {
	SessionID string         `bson:"sessionID"`
	Hour      time.Time      `bson:"hour"`
	Minutes   map[string]int `bson:"minutes"`
}

// activityID: a session id belongs to one person of a tenant (ErrSessionTaken).
func activityID(tenantID, sessionID string, hour time.Time) bson.D {
	return bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldSessionID, Value: sessionID}, {Key: fieldHour, Value: hour}}
}

func (s *MongoStorage) countActivity(ctx context.Context, e *model.Event) error {
	if !model.CountsAsWork(e.HookEvent) {
		return nil
	}
	at := e.ReceivedAt.UTC()
	hour := at.Truncate(time.Hour)
	_, err := s.activity.UpdateOne(ctx, bson.D{{Key: "_id", Value: activityID(tenant.MustGet(ctx), e.SessionID, hour)}}, bson.D{
		{Key: "$setOnInsert", Value: bson.D{
			{Key: "tenantID", Value: tenant.MustGet(ctx)}, {Key: fieldOwner, Value: mg.OwnerOf(ctx)},
			{Key: fieldSessionID, Value: e.SessionID}, {Key: fieldHour, Value: hour},
		}},
		{Key: "$inc", Value: bson.D{{Key: fieldMinutes + "." + strconv.Itoa(at.Minute()), Value: 1}}},
	}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("count session activity: %w", err)
	}
	return nil
}

// ActivityOf returns the strips of the person's sessions up to now. A session
// without an event in that time is missing. The documents are read by their id.
func (s *MongoStorage) ActivityOf(ctx context.Context, sessionIDs []string, now time.Time) (map[string]model.ActivityStrip, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	start := model.ActivityStart(now)
	var ids bson.A
	for hour := start.Truncate(time.Hour); !hour.After(now); hour = hour.Add(time.Hour) {
		for _, id := range sessionIDs {
			ids = append(ids, activityID(tenant.MustGet(ctx), id, hour))
		}
	}
	cur, err := s.activity.Find(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}}),
		options.Find().SetBatchSize(int32(min(len(ids)+1, 1000)))) // a full batch would ask for one more
	if err != nil {
		return nil, fmt.Errorf("find session activity: %w", err)
	}
	var hours []activityHour
	if err := cur.All(ctx, &hours); err != nil {
		return nil, fmt.Errorf("decode session activity: %w", err)
	}
	out := make(map[string]model.ActivityStrip, len(sessionIDs))
	for i := range hours {
		h := &hours[i]
		strip := out[h.SessionID]
		for m, n := range h.Minutes {
			minute, err := strconv.Atoi(m)
			if err != nil {
				return nil, fmt.Errorf("minute %q of session activity: %w", m, err)
			}
			strip.Add(h.Hour.Add(time.Duration(minute)*time.Minute), start, n)
		}
		out[h.SessionID] = strip
	}
	return out, nil
}

func (s *MongoStorage) ensureActivityIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.activity, []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldHour, Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(activityKept.Seconds()))},
	})
	if err != nil {
		return fmt.Errorf("ensure session activity indexes: %w", err)
	}
	return nil
}

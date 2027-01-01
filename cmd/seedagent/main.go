// Command seedagent inserts fake agent data (a bound Claude Code session,
// its events and a transcript) for one task of the LOCAL dev database, so
// the Agent tab, the Sessions tab, the liveness line and the freshness dots
// can be checked in a browser without running a real agent.
//
//	go run ./cmd/seedagent -task HERO-1           # insert
//	go run ./cmd/seedagent -task HERO-1 -remove   # delete what it inserted
//
// It is a development tool: it refuses to run unless APP_ENV is not
// production and the Mongo URI points at localhost. Everything it writes
// has a session id starting with "seed-agent-", which is how -remove finds
// it again without touching real sessions.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/utc"
)

// sessionPrefix marks every seeded document.
const sessionPrefix = "seed-agent-"

func main() {
	utc.MustSetUTC()
	key, remove := parseArgs(os.Args[1:])
	if err := run(key, remove); err != nil {
		fmt.Fprintln(os.Stderr, "seedagent:", err)
		os.Exit(1)
	}
}

// parseArgs reads "-task KEY" and "-remove" (no flag package needed for two options).
func parseArgs(args []string) (key string, remove bool) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-task":
			if i+1 < len(args) {
				key = args[i+1]
				i++
			}
		case "-remove":
			remove = true
		}
	}
	return key, remove
}

// localOnly refuses anything that could be a shared or production database.
func localOnly(uri string) error {
	if env := strings.ToLower(os.Getenv("APP_ENV")); env == "production" || env == "prod" {
		return errors.New("APP_ENV is production: this tool is for the local dev database only")
	}
	u, err := url.Parse(uri)
	if err != nil {
		return fmt.Errorf("parse MONGO_URI: %w", err)
	}
	if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
		return fmt.Errorf("MONGO_URI host %q is not localhost: this tool is for the local dev database only", h)
	}
	return nil
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func run(key string, remove bool) error {
	if !strings.Contains(key, "-") {
		return errors.New("usage: seedagent -task KEY-1 [-remove]")
	}
	uri := env("MONGO_URI", "mongodb://localhost:27117")
	if err := localOnly(uri); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = client.Disconnect(context.Background()) }()
	db := client.Database(env("MONGO_DATABASE", "iamhero"))

	sid := sessionPrefix + strings.ToLower(key)
	if remove {
		return unseed(ctx, db, sid)
	}
	var task struct {
		ID       bson.ObjectID `bson:"_id"`
		TenantID string        `bson:"tenantID"`
	}
	if err := db.Collection("tasks").FindOne(ctx, bson.D{{Key: "key", Value: key}}).Decode(&task); err != nil {
		return fmt.Errorf("task %s not found in the local database: %w", key, err)
	}
	if err := unseed(ctx, db, sid); err != nil { // re-running replaces the old seed
		return err
	}
	return seed(ctx, db, &seedTarget{TenantID: task.TenantID, TaskID: task.ID, TaskKey: key, SessionID: sid, Now: utc.Now()})
}

// unseed deletes the seeded documents of one session id from the four collections.
func unseed(ctx context.Context, db *mongo.Database, sid string) error {
	for _, c := range []string{"agent_sessions", "agent_session_tasks", "agent_events", "agent_transcripts"} {
		res, err := db.Collection(c).DeleteMany(ctx, bson.D{{Key: "sessionID", Value: sid}})
		if err != nil {
			return fmt.Errorf("delete from %s: %w", c, err)
		}
		fmt.Printf("%s: removed %d\n", c, res.DeletedCount)
	}
	return nil
}

// seedTarget is the task the fake session is bound to.
type seedTarget struct {
	TenantID  string
	TaskID    bson.ObjectID
	TaskKey   string
	SessionID string
	Now       time.Time
}

// seed inserts the session, its interval, the events and the transcript.
func seed(ctx context.Context, db *mongo.Database, t *seedTarget) error {
	started := t.Now.Add(-2 * time.Hour)
	session := model.Session{
		TenantID: t.TenantID, SessionID: t.SessionID, TaskID: &t.TaskID, TaskKey: t.TaskKey,
		Machine: "seed-mac", Cwd: seedCwd, GitBranch: "main", LastEventAt: t.Now, LastTool: "Bash", CreatedAt: started,
	}
	interval := model.Interval{TenantID: t.TenantID, SessionID: t.SessionID, TaskID: t.TaskID, TaskKey: t.TaskKey, From: started}
	if _, err := db.Collection("agent_sessions").InsertOne(ctx, session); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	if _, err := db.Collection("agent_session_tasks").InsertOne(ctx, interval); err != nil {
		return fmt.Errorf("insert interval: %w", err)
	}
	if _, err := db.Collection("agent_events").InsertMany(ctx, seedEvents(t)); err != nil {
		return fmt.Errorf("insert events: %w", err)
	}
	if _, err := db.Collection("agent_transcripts").InsertOne(ctx, seedTranscript(t, started)); err != nil {
		return fmt.Errorf("insert transcript: %w", err)
	}
	fmt.Printf("seeded session %s on %s: 1 session, 1 interval, 10 events, 1 transcript\n", t.SessionID, t.TaskKey)
	return nil
}

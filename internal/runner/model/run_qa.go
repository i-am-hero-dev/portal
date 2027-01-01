package model

import "go.mongodb.org/mongo-driver/v2/bson"

// QAPipeline walks a throwaway app against the contract of an epic. A runner lists it
// when it can: build the app at a commit, sign in as each role and let an agent use it.
// iamhero starts such a run by itself; nobody picks it for a task.
const QAPipeline = "epic-qa@v1"

// QALane is the lane of the run: it runs next to a session that works on the epic.
const QALane = "epic-qa"

// QAJob is what such a run walks. The brief of the walker is TaskData.
type QAJob struct {
	ProjectID bson.ObjectID `bson:"projectID" json:"-"`
	Repo      string        `bson:"repo"      json:"repo"` // owner/name
	SHA       string        `bson:"sha"       json:"sha"`  // the commit the app is built at
	Model     string        `bson:"model"     json:"model"`
	Roles     []QARole      `bson:"roles"     json:"roles"`
}

// QARole is a role of the app; a POST to Login signs it in.
type QARole struct {
	Name  string `bson:"name"  json:"name"`
	Login string `bson:"login" json:"login"`
}

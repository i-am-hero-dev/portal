package model

// Publish is the version of a library that a yes to a question publishes:
// iamhero puts the tag Version on the commit SHA of Repo.
type Publish struct {
	Repo    string `bson:"repo"    json:"repo"`    // owner/name
	Version string `bson:"version" json:"version"` // v1.2.3
	SHA     string `bson:"sha"     json:"sha"`     // the full id of the reviewed commit
}

// MayPublish reports whether the owner took the recommendation of a question that
// asks to publish. An answer in their own words, or one that an agent recorded from
// a chat, publishes nothing.
func (q *Question) MayPublish() bool {
	return q.Publish != nil && q.AnsweredAt != nil && q.AnsweredWith == AnswerRecommended
}

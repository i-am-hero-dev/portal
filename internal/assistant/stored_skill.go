package assistant

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// StoredSkill serves the last successfully fetched platform skill.
type StoredSkill struct {
	coll *mongo.Collection
	name string
}

// NewStoredSkill opens the stored copy of the skill called name.
func NewStoredSkill(ses *mg.Session, name string) *StoredSkill {
	return &StoredSkill{coll: ses.Collection("platform_skills"), name: name}
}

// SkillText returns the stored text however old it is; ErrSkillNotLoaded when
// there is none. It never asks GitHub.
func (s *StoredSkill) SkillText(ctx context.Context) (string, error) {
	var doc struct {
		Text string `bson:"text"`
	}
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: s.name}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) || (err == nil && doc.Text == "") {
		return "", ErrSkillNotLoaded
	}
	if err != nil {
		return "", fmt.Errorf("read stored interview skill: %w", err)
	}
	return doc.Text, nil
}

// Refresh runs in the waiter. The prior copy remains readable on failure.
func (s *StoredSkill) Refresh(ctx context.Context, source SkillSource) error {
	text, err := source.SkillText(ctx)
	if err != nil {
		return err
	}
	if text == "" {
		return errors.New("the interview skill is empty at its source")
	}
	_, err = s.coll.UpdateByID(ctx, s.name, bson.D{{Key: "$set", Value: bson.D{
		{Key: "text", Value: text}, {Key: "refreshedAt", Value: utc.Now()},
	}}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("store interview skill: %w", err)
	}
	return nil
}

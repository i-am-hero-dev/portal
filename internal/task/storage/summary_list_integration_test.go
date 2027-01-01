//go:build integration

package storage_test

import (
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/mg/mgtest"
)

// summaries puts count in-progress tasks A-1.. of one project into an empty collection.
func (s *TaskStorageSuite) summaries(tid string, project bson.ObjectID, count int) []bson.ObjectID {
	ids := make([]bson.ObjectID, count)
	docs := make([]any, count)
	for i := range count {
		t := s.newTask(tid, fmt.Sprintf("A-%d", i+1), project)
		t.ID, t.Number, t.Status = bson.NewObjectID(), int64(i+1), model.StatusInProgress
		t.Description = strings.Repeat("x", 8192)
		ids[i], docs[i] = t.ID, t
	}
	_, err := s.ses.Collection("tasks").InsertMany(tenantCtx(tid), docs)
	s.Require().NoError(err)
	return ids
}

// A list of a project is one read through an index that also gives the order,
// newest first, subtasks included and without the long texts.
func (s *TaskStorageSuite) TestFindSummaries_OneOrderedReadOfAWholeProject() {
	const tid = "tenant-summaries"
	ctx, project := tenantCtx(tid), bson.NewObjectID()
	ids := s.summaries(tid, project, 500)
	_, err := s.ses.Collection("tasks").UpdateByID(ctx, ids[1], bson.M{"$set": bson.M{"parentTaskID": ids[0]}})
	s.Require().NoError(err)

	var rows []*model.Task
	var keys map[bson.ObjectID]string
	ops := mgtest.Profile(s.T(), s.ses.Collection("tasks").Database(), "tasks", func() {
		rows, keys, err = s.store.FindSummaries(ctx, &task.SummaryFilter{ProjectIDs: []bson.ObjectID{project}, Status: model.StatusInProgress})
	})
	s.Require().NoError(err)
	s.Require().Len(rows, 500)
	s.Equal([]string{"A-500", "A-499"}, []string{rows[0].Key, rows[1].Key})
	s.Equal("A-1", keys[*rows[498].ParentTaskID], "the subtask is listed and names its parent")
	s.Empty(rows[0].Description)
	s.Require().Len(ops, 1, "no task names one outside the list")
	s.True(strings.HasPrefix(ops[0].Plan, "IXSCAN"), ops[0].Plan)
	s.False(ops[0].HasSort, ops[0].Plan)
}

// Named tasks are read alone, with the keys of the tasks they name; what is
// deleted, of another project or outside the caller's areas is not there.
func (s *TaskStorageSuite) TestFindSummaries_NamedTasksAlone() {
	const tid = "tenant-named"
	ctx, work, home := tenantCtx(tid), bson.NewObjectID(), bson.NewObjectID()
	ids := s.summaries(tid, work, 500)
	coll := s.ses.Collection("tasks")
	other := s.newTask(tid, "B-100", home)
	other.ID = bson.NewObjectID()
	_, err := coll.InsertOne(ctx, other)
	s.Require().NoError(err)
	_, err = coll.UpdateByID(ctx, ids[99], bson.M{"$set": bson.M{"parentTaskID": ids[49], "dependsOn": bson.A{ids[59], other.ID}}})
	s.Require().NoError(err)
	_, err = coll.UpdateByID(ctx, ids[199], bson.M{"$set": bson.M{"deletedAt": other.ID.Timestamp()}})
	s.Require().NoError(err)

	filter := &task.SummaryFilter{ProjectIDs: []bson.ObjectID{work}, Refs: []string{"A-100", "A-300", strings.ToUpper(ids[399].Hex()), "A-200", "B-100"}}
	var rows []*model.Task
	var keys map[bson.ObjectID]string
	ops := mgtest.Profile(s.T(), coll.Database(), "tasks", func() {
		rows, keys, err = s.store.FindSummaries(ctx, filter)
	})
	s.Require().NoError(err)
	s.Equal([]string{"A-400", "A-300", "A-100"}, summaryKeys(rows))
	s.Equal([]string{"A-50", "A-60", "B-100"}, []string{keys[ids[49]], keys[ids[59]], keys[other.ID]})
	examined := int64(0)
	for _, op := range ops {
		examined += op.DocsExamined
	}
	s.LessOrEqual(examined, int64(20), "of 500 tasks")

	limited := areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work}})
	rows, keys, err = s.store.FindSummaries(limited, &task.SummaryFilter{ProjectIDs: []bson.ObjectID{work, home}, Refs: []string{"A-100", "B-100"}})
	s.Require().NoError(err)
	s.Equal([]string{"A-100"}, summaryKeys(rows))
	s.NotContains(keys, other.ID, "a hidden dependency has no key")
}

func summaryKeys(ts []*model.Task) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Key)
	}
	return out
}

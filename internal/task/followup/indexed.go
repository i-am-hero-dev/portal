package followup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Records owns the project-wide reservations. False means re-read after a concurrent write.
type Records interface {
	Findings(context.Context, bson.ObjectID, []string, model.FindingReview) (map[string]model.FindingRecord, error)
	WriteFindings(context.Context, bson.ObjectID, []model.FindingWrite) (bool, error)
}

func (s *Service) WithRecords(r Records) *Service { s.records = r; return s }

type batch struct {
	source  *model.Task
	verdict string
	start   time.Time
	keys    []string
	points  map[string]model.ReviewPoint
	reused  map[string]bool
}

func (s *Service) indexed(ctx context.Context, t *model.Task, verdict, sha string, points []model.ReviewPoint) (string, error) {
	if verdict == "" {
		id := model.FilingID(ctx)
		if id.IsZero() {
			id = bson.NewObjectID()
		}
		verdict = id.Hex()
	}
	start, _ := ctx.Value(startKey{}).(time.Time)
	b := batch{source: t, verdict: verdict, start: start, points: map[string]model.ReviewPoint{}}
	for _, p := range points {
		k := p.FindingKey()
		if _, ok := b.points[k]; !ok {
			b.keys = append(b.keys, k)
			b.points[k] = p
		}
	}
	for range 5 {
		dest, key, err := s.attempt(ctx, &b, sha)
		if err != nil {
			return "", err
		}
		if dest == nil {
			continue
		}
		for i := range points {
			points[i].Destination = dest[points[i].FindingKey()]
			points[i].Reused = b.reused[points[i].FindingKey()]
		}
		return key, nil
	}
	return "", errx.Conflict("review findings changed during filing, retry")
}

// markerOf follows the original generation on a retry, even after a later recurrence.
func (b *batch) markerOf(row model.FindingRecord) (string, bool) {
	for _, ref := range row.Reviews {
		if ref.Source == b.source.ID && ref.Verdict == b.verdict {
			return ref.Marker, true
		}
	}
	return row.Marker, false
}

func (b *batch) change(k, prev, marker, dest string) model.FindingWrite {
	return model.FindingWrite{Key: k, Previous: prev, Destination: dest, Review: model.FindingReview{Source: b.source.ID, Verdict: b.verdict, Marker: marker}}
}

func (b *batch) holders(ctx context.Context, s *Service, rows map[string]model.FindingRecord) (map[string]*model.Task, error) {
	var keys []string
	for _, k := range b.keys {
		p := b.points[k]
		keys = append(keys, filedKey(b.verdict, &p))
	}
	for _, row := range rows {
		marker, _ := b.markerOf(row)
		keys = append(keys, marker)
	}
	out := map[string]*model.Task{}
	if len(keys) == 0 {
		return out, nil
	}
	found, err := s.links.ListByFiledPoints(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("find reserved destinations: %w", err)
	}
	for _, t := range found {
		if t.ProjectID != b.source.ProjectID || t.TenantID != b.source.TenantID {
			continue
		}
		for _, key := range t.FiledPoints {
			out[key] = t
		}
	}
	return out, nil
}

func (b *batch) covers(t *model.Task) bool {
	return t.DeletedAt == nil && (!model.IsClosed(t.Status) || t.Status == model.StatusDone && !b.start.IsZero() && t.ClosedSince().After(b.start))
}

// attempt reserves a unique task marker before writing. The task write and the reservation
// may survive independently, so even a reservation without a destination is looked up.
func (s *Service) attempt(ctx context.Context, b *batch, sha string) (map[string]string, string, error) {
	rows, err := s.records.Findings(ctx, b.source.ProjectID, b.keys, model.FindingReview{Source: b.source.ID, Verdict: b.verdict})
	if err != nil {
		return nil, "", err
	}
	holders, err := b.holders(ctx, s, rows)
	if err != nil {
		return nil, "", err
	}
	var reserve, finish []model.FindingWrite
	var work []model.ReviewPoint
	var markers []string
	b.reused = map[string]bool{}
	dest := map[string]string{}
	first := ""
	for _, k := range b.keys {
		p := b.points[k]
		if prev := holders[filedKey(b.verdict, &p)]; prev != nil {
			dest[k], b.reused[k] = prev.Key, true
			if first == "" {
				first = prev.Key
			}
			continue
		}
		row := rows[k]
		marker, replay := b.markerOf(row)
		holder := holders[marker]
		if holder != nil && (replay || b.covers(holder)) {
			dest[k] = holder.Key
			b.reused[k] = true
			if first == "" {
				first = holder.Key
			}
			if marker == row.Marker && (!replay || row.Destination == "") {
				finish = append(finish, b.change(k, marker, marker, holder.Key))
			}
			continue
		}
		if holder == nil && (marker != row.Marker || row.Destination != "") {
			return nil, "", errx.Conflict("the recorded follow-up task is unavailable")
		}
		if marker == "" || holder != nil {
			marker = "finding/" + bson.NewObjectID().Hex()
			reserve = append(reserve, b.change(k, row.Marker, marker, ""))
		}
		markers = append(markers, marker)
		work = append(work, b.points[k])
		finish = append(finish, b.change(k, marker, marker, ""))
	}
	if ok, e := s.records.WriteFindings(ctx, b.source.ProjectID, reserve); e != nil || !ok {
		return nil, "", e
	}
	if len(work) > 0 {
		first, err = s.write(ctx, b.source, sha, work, markers)
		var conflict *errx.Error
		if errors.As(err, &conflict) && conflict.Kind() == errx.KindConflict {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		for i := range finish {
			if finish[i].Destination == "" {
				finish[i].Destination = first
				dest[finish[i].Key] = first
			}
		}
	}
	if ok, e := s.records.WriteFindings(ctx, b.source.ProjectID, finish); e != nil || !ok {
		return nil, "", e
	}
	return dest, first, nil
}

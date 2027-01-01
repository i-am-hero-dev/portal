package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ownerLabel is the author of an owner line when the caller gives none.
const ownerLabel = "owner"

// PostAsOwner stores a request line written by the owner and hands its full
// text to every open member of the room. It is a request (the owner asks
// the room for something) and is not throttled: the owner is not a looping
// agent, and a notification with no text would hide what was asked. The
// delivery is the session-message path, so it reaches a session after its
// current turn and an answer to it stays with the owner.
//
// The web page that lets the owner write calls it. The line is stored first,
// so a failed delivery never loses the line; the returned delivery says who
// got it, and RetryOwnerLine sends to the ones that did not.
func (s *Service) PostAsOwner(ctx context.Context, in *room.OwnerInput) (*model.Line, *model.Delivery, error) {
	ref, err := model.ParseRoom(in.Room)
	if err != nil {
		return nil, nil, err
	}
	text, err := model.CleanText(in.Text)
	if err != nil {
		return nil, nil, err
	}
	author := strings.TrimSpace(in.Author)
	if author == "" {
		author = ownerLabel
	}
	if utf8.RuneCountInString(author) > maxAuthorLen {
		return nil, nil, errx.Validation("author is too long")
	}
	if err = s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return nil, nil, err
	}
	l := &model.Line{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), Room: ref.Name, ProjectKey: ref.ProjectKey,
		Kind: model.KindRequest, Text: text, Author: author, FromOwner: true, OwnerID: actor.OwnerOr(ctx, tenant.Get(ctx)), CreatedAt: s.cfg.Clock(),
	}
	if err = s.cfg.Storage.Insert(ctx, l); err != nil {
		return nil, nil, err
	}
	s.announce(ctx, l)
	return l, s.deliverOwnerLine(ctx, l, ref), nil
}

// RetryOwnerLine sends an owner line again to the current members that do
// not have it yet. Only the owner's lines are delivered in full, so any
// other line is refused.
func (s *Service) RetryOwnerLine(ctx context.Context, name, lineID string) (*model.Delivery, error) {
	ref, err := model.ParseRoom(name)
	if err != nil {
		return nil, err
	}
	id, err := bson.ObjectIDFromHex(lineID)
	if err != nil {
		return nil, errx.Validation("line id is not valid")
	}
	if err = s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return nil, err
	}
	l, err := s.cfg.Storage.Find(ctx, ref.Name, id)
	if err != nil {
		return nil, err
	}
	if !l.FromOwner {
		return nil, errx.Validation("only the owner's lines are sent in full")
	}
	// Another member's line would reach the caller's agents as the caller's own request.
	if !l.WrittenBy(actor.OwnerOr(ctx, tenant.Get(ctx))) {
		return nil, errx.Validation("only the person who wrote a line sends it again")
	}
	return s.deliverOwnerLine(ctx, l, ref), nil
}

// deliverOwnerLine sends the full text of an owner line to every member that
// does not have it yet, and records each one that got it. A member that
// cannot be reached is counted as failed, not dropped: the panel offers a
// retry for it.
func (s *Service) deliverOwnerLine(ctx context.Context, l *model.Line, ref model.Ref) *model.Delivery {
	d := &model.Delivery{LineID: l.ID.Hex()}
	if s.cfg.Notifier == nil || s.cfg.Sessions == nil {
		return d
	}
	members, err := s.roomMembers(ctx, ref)
	if err != nil {
		logctx.L(ctx, s.log()).Warn("owner line: find members", zap.String("room", l.Room), zap.Error(err))
		d.MembersUnknown = true
		return d
	}
	had := make(map[string]bool, len(l.DeliveredTo))
	for _, id := range l.DeliveredTo {
		had[id] = true
	}
	text := "[request from the owner in #" + l.Room + "]\n" + l.Text
	d.Members = len(members)
	for i := range members {
		id := members[i].Session
		if had[id] {
			d.Sent++
			continue
		}
		if err := s.cfg.Notifier.NotifyRoom(ctx, id, text, "room #"+l.Room, l.Room); err != nil {
			logctx.L(ctx, s.log()).Warn("owner line: deliver", zap.String("room", l.Room), zap.String("session", id), zap.Error(err))
			d.Failed++
			continue
		}
		d.Sent++
		// Not recording it only means a retry could send this session the
		// text a second time; the send itself succeeded.
		if err := s.cfg.Storage.MarkDelivered(ctx, l.Room, l.ID, id); err != nil {
			logctx.L(ctx, s.log()).Warn("owner line: mark delivered", zap.String("room", l.Room), zap.String("session", id), zap.Error(err))
		}
	}
	return d
}

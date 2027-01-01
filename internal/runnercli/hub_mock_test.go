package runnercli

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// hubScript is what a Transport mock answers. A nil part answers as a hub with no App.
type hubScript struct {
	hello     func(context.Context, *proto.Hello) (*proto.HelloResponse, error)
	lease     func(context.Context) (*proto.Run, error)
	report    func(context.Context, string, *proto.Report) (*proto.ReportReply, error)
	pushToken func(context.Context, string, string) (string, error)
	deliver   func(context.Context, string, *proto.Delivery) error
	handover  func(context.Context, string, bool) error
	attach    func(context.Context, string, string, []byte) error
}

// fill sets the parts that a test left out; its lease has no run until the loop stops.
func (s *hubScript) fill() {
	if s.hello == nil {
		s.hello = func(context.Context, *proto.Hello) (*proto.HelloResponse, error) { return &proto.HelloResponse{}, nil }
	}
	if s.lease == nil {
		s.lease = func(ctx context.Context) (*proto.Run, error) {
			<-ctx.Done()
			return nil, nil
		}
	}
	if s.report == nil {
		s.report = func(context.Context, string, *proto.Report) (*proto.ReportReply, error) {
			return &proto.ReportReply{}, nil
		}
	}
	if s.pushToken == nil {
		s.pushToken = func(context.Context, string, string) (string, error) { return "", errors.New("no app") }
	}
	if s.deliver == nil {
		s.deliver = func(context.Context, string, *proto.Delivery) error { return nil }
	}
	if s.handover == nil {
		s.handover = func(context.Context, string, bool) error { return nil }
	}
	if s.attach == nil {
		s.attach = func(context.Context, string, string, []byte) error { return nil }
	}
}

func hubMock(t *testing.T, s hubScript) *mocks.Transport {
	t.Helper()
	s.fill()
	m, anyArg := mocks.NewTransport(t), mock.Anything
	m.EXPECT().Hello(anyArg, anyArg).RunAndReturn(s.hello).Maybe()
	m.EXPECT().Lease(anyArg, anyArg).RunAndReturn(func(ctx context.Context, _ bool) (*proto.Run, error) { return s.lease(ctx) }).Maybe()
	m.EXPECT().Report(anyArg, anyArg, anyArg).RunAndReturn(s.report).Maybe()
	m.EXPECT().PushToken(anyArg, anyArg, anyArg).RunAndReturn(s.pushToken).Maybe()
	m.EXPECT().OpenPR(anyArg, anyArg, anyArg).Return(nil, errors.New("no app")).Maybe()
	m.EXPECT().Deliver(anyArg, anyArg, anyArg).RunAndReturn(s.deliver).Maybe()
	m.EXPECT().Handover(anyArg, anyArg, anyArg).RunAndReturn(s.handover).Maybe()
	m.EXPECT().AttachFile(anyArg, anyArg, anyArg, anyArg).RunAndReturn(s.attach).Maybe()
	return m
}

// heard is what runUntil knows of the hub of a test: its news and its last report.
type heard struct {
	news <-chan struct{}
	last func() string
}

// heardBy holds the heard of each test that has a hub that tells.
var heardBy sync.Map

func listen(t *testing.T, news *hubNews, last func() string) {
	t.Helper()
	heardBy.Store(t, heard{news.news(), last})
	t.Cleanup(func() { heardBy.Delete(t) })
}

package apps

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	appmocks "iamhero.dev/internal/apps/mocks"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handout"
	handmocks "iamhero.dev/internal/orchestrator/handout/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	orchviews "iamhero.dev/internal/orchestrator/views"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/utc"
)

// Chosen sessions that 100 newer ones pushed out of the recent list are the same
// to the page, to MCP and to the hand-out: a quiet one with a live channel stays,
// a gone one is hidden after a day and after a week, and its choice is kept.
func TestOpenSessions_PastTheRecentList(t *testing.T) {
	for name, gone := range map[string]time.Duration{"a day": 25 * time.Hour, "a week": 8 * 24 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			project, now := bson.NewObjectID(), utc.Now()
			row := func(id string, seen time.Duration, channel, manager bool) eventmodel.SessionRow {
				r := eventmodel.SessionRow{
					Session: eventmodel.Session{SessionID: id, LastEventAt: now.Add(-seen)}, NoWork: manager, NoReview: manager,
					ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: project}},
				}
				if channel {
					r.ChannelSeenAt = &now
				}
				return r
			}
			var recent []eventmodel.SessionRow
			for i := range 100 {
				recent = append(recent, row(fmt.Sprintf("newer-%d", i), time.Minute, false, false))
			}
			chosen := []eventmodel.SessionRow{row("live", 8*24*time.Hour, true, false), row("pm", time.Minute, false, true), row("gone", gone, false, false)}
			set := &orchmodel.Settings{Sessions: []string{"live", "pm", "gone"}}
			list, one, settings := appmocks.NewSessionLister(t), handmocks.NewSessions(t), appmocks.NewChosenReader(t)
			list.EXPECT().ListSessionsWith(mock.Anything, set.Sessions).Return(append(recent, chosen...), nil)
			settings.EXPECT().Get(mock.Anything, project).Return(set, nil)
			for i := range chosen {
				one.EXPECT().GetSession(mock.Anything, chosen[i].SessionID).Return(&chosen[i], nil)
			}
			open, err := projectSessions{list: list, settings: settings}.OpenSessions(t.Context(), project)
			require.NoError(t, err)

			page := orchviews.NewSettingsView(&projectmodel.Project{ID: project}, &orchestrator.State{Settings: set, At: now}, open)
			var onPage []string
			for _, c := range page.Sessions {
				if c.Use != "" {
					onPage = append(onPage, c.ID)
				}
			}
			var out mcpserver.OrchestratorOut
			mcpserver.ListedSessions(&out, set, open)
			var overMCP []string
			for _, s := range out.Sessions {
				if s.Use == orchmodel.UseTasks {
					overMCP = append(overMCP, s.SessionID)
				}
			}
			given, err := (&handout.Hands{Sessions: one}).Open(t.Context(), project, set.Sessions)
			require.NoError(t, err)

			assert.Equal(t, []string{"live"}, onPage)
			assert.Equal(t, onPage, overMCP)
			assert.Equal(t, onPage, given)
			assert.Equal(t, []string{"tasks:gone"}, page.Kept)
		})
	}
}

// A session that just told of itself is read by its id, not from the recent list.
func TestPickUp_ResolvesTheSessionByItsID(t *testing.T) {
	project := bson.NewObjectID()
	list := appmocks.NewSessionLister(t)
	list.EXPECT().SessionsWithProjects(mock.Anything, []string{"pm"}).Return([]eventmodel.SessionRow{{
		Session: eventmodel.Session{SessionID: "pm", LastEventAt: utc.Now()}, NoWork: true, ProjectsKnown: true,
	}}, nil).Once()
	list.EXPECT().SessionsWithProjects(mock.Anything, []string{"none"}).Return(nil, nil).Once()
	list.EXPECT().SessionsWithProjects(mock.Anything, []string{"unread"}).Return([]eventmodel.SessionRow{{}}, nil).Once()
	p := projectSessions{list: list}

	got, err := p.Session(t.Context(), project, "pm")
	require.NoError(t, err)
	assert.True(t, got.Refuses(orchmodel.UseTasks))
	got, err = p.Session(t.Context(), project, "none")
	require.NoError(t, err)
	assert.Nil(t, got)
	_, err = p.Session(t.Context(), project, "unread")
	require.Error(t, err, "rules or keys that were not read decide nothing")
}

// Many chosen ids are one read, and unread rules decide nothing for any of them.
func TestOpenSessions_SessionsByID(t *testing.T) {
	project := bson.NewObjectID()
	row := func(id string) eventmodel.SessionRow {
		return eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id, LastEventAt: utc.Now()}, ProjectsKnown: true}
	}
	list := appmocks.NewSessionLister(t)
	list.EXPECT().SessionsWithProjects(mock.Anything, []string{"a", "gone", "b"}).Return([]eventmodel.SessionRow{row("a"), row("b")}, nil).Once()
	list.EXPECT().SessionsWithProjects(mock.Anything, []string{"a", "unread"}).
		Return([]eventmodel.SessionRow{row("a"), {}}, nil).Once()
	p := projectSessions{list: list}

	got, err := p.SessionsByID(t.Context(), project, []string{"a", "gone", "b"})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].ID)
	assert.True(t, got[0].Ended, "it is not in the project")
	_, err = p.SessionsByID(t.Context(), project, []string{"a", "unread"})
	require.Error(t, err)
}

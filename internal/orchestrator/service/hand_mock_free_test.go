package service

import (
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Who is able and free is never derived: a case states each answer, in the order of the calls.

// sees states the next read of the listed sessions: all are able, and these are free.
func (r *handRig) sees(free ...string) { r.seesAble(r.set.Sessions, free...) }

// seesAble states which listed sessions wait for no limit, and which of those are free.
func (r *handRig) seesAble(able []string, free ...string) {
	r.out.EXPECT().Able(mock.Anything, r.set.ProjectID, r.set.Sessions).Return(able, nil).Once()
	if len(able) > 0 {
		r.events.EXPECT().Free(mock.Anything, able, r.now).Return(free, nil).Once()
	}
}

// seesNoFree states the next read of the listed sessions: all able, and the read of the free fails.
func (r *handRig) seesNoFree() {
	r.out.EXPECT().Able(mock.Anything, r.set.ProjectID, r.set.Sessions).Return(r.set.Sessions, nil).Once()
	r.events.EXPECT().Free(mock.Anything, r.set.Sessions, r.now).Return(nil, errStore).Once()
}

// able states the answer about the limit of one session: itself, or nothing.
func (r *handRig) able(session string, answer ...string) {
	r.out.EXPECT().Able(mock.Anything, r.set.ProjectID, []string{session}).Return(answer, nil).Once()
}

// freeBut states whether the session has no other work than mine.
func (r *handRig) freeBut(session string, mine bson.ObjectID, answer ...string) {
	r.events.EXPECT().FreeBut(mock.Anything, []string{session}, mine, r.now).Return(answer, nil).Once()
}

// fits states one check of a session that is able and free.
func (r *handRig) fits(session string, mine bson.ObjectID) {
	r.able(session, session)
	r.freeBut(session, mine, session)
}

// gives states the checks before and after the write of a hand-out that takes.
func (r *handRig) gives(session string, k *taskmodel.Task) {
	r.fits(session, bson.ObjectID{})
	r.fits(session, k.ID)
}

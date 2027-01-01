package sessionrelay

import "context"

// closed are the announced sessions whose SessionEnd may be told now. It is the
// only place that decides it, by one rule:
//
//	A session is ended only when its thread is not in codexOpen.known, or when
//	its folder is known and not served.
//
// known gets a thread each time the daemon says that it holds it, metadata or
// not (note, reopen), and loses it only by a proof that is newer than that: the
// same connection goes on without it (note), or no terminal that could hold it
// runs (dropClosed). So an end that the hub did not take is void as soon as the
// thread is held again, and another end needs another proof, also after a
// restart of the daemon or of this runner (recall). Turning the channel off
// empties known: the person wants no Codex session on the hub.
//
// What the rule cannot see is a thread that was opened again and that no answer
// of the daemon showed to a runner yet. While the daemon is silent and any
// terminal runs, the ends wait for that reason.
func (l *CodexLink) closed(ctx context.Context) (sids []string) {
	for sid := range l.ann.seen {
		k := l.open.known[sid]
		if k == nil || (k.Cwd != "" && !l.inFolders(k.Cwd)) {
			sids = append(sids, sid)
		}
	}
	if len(sids) > 0 && l.open.silent {
		if ages, err := l.terminals(ctx); err != nil || len(ages) > 0 {
			return nil
		}
	}
	return sids
}

// serves: a thread whose folder is not known is neither announced nor written to.
func (l *CodexLink) serves(cwd string) bool {
	return cwd != "" && l.inFolders(cwd)
}

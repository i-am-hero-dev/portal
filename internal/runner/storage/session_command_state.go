package storage

import (
	"time"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

func finishCommand(c *proto.SessionCommand, now time.Time, state string) {
	c.State = state
	c.FinishedAt = &now
}

func commandTransition(c *proto.SessionCommand, q *proto.CommandRequest, now time.Time) (bool, error) {
	if q.Op == proto.CommandStatus {
		return false, nil
	}
	if q.Op == proto.CommandCancel {
		if c.State == proto.CommandQueued {
			finishCommand(c, now, proto.CommandCancelled)
			return true, nil
		}
		return false, nil
	}
	if q.Op != proto.CommandReceipt || c.Keeper != q.Keeper {
		return false, errx.Conflict("invalid receipt")
	}
	if c.State == q.State || (q.State == proto.CommandDelivered && c.DeliveredAt != nil) {
		return false, nil
	}
	switch q.State {
	case proto.CommandDelivered:
		if c.State == proto.CommandSending {
			c.State = q.State
			c.DeliveredAt = &now
			return true, nil
		}
	case proto.CommandExecuted:
		if c.State == proto.CommandDelivered {
			finishCommand(c, now, q.State)
			return true, nil
		}
	case proto.CommandFailed, proto.CommandUncertain:
		if c.State == proto.CommandSending || c.State == proto.CommandDelivered {
			finishCommand(c, now, q.State)
			return true, nil
		}
	}
	return false, errx.Conflict("command receipt out of order")
}

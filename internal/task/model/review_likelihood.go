package model

import (
	"fmt"
	"strings"
)

// How likely a finding is to hit production. Every point of review_task says which one,
// with the steps that lead there: a theoretical race must not weigh as much as a bug
// that every user hits, or each round of review finds one more rare order and the task
// goes back again and again.
const (
	LikelyNow         = "now"         // normal use on prod hits it today, or a test or log shows it
	LikelySometimes   = "sometimes"   // a real but uncommon condition (retry, restart, slow remote) that prod sees weekly
	LikelyTheoretical = "theoretical" // needs an order or input nobody has seen
)

// Harms that send a task back however unlikely they are.
const (
	HarmDataLoss       = "data_loss"
	HarmSecurity       = "security"
	HarmBrokenMain     = "broken_main"
	HarmUnreviewedShip = "unreviewed_ship" // a merge or a deploy without an ok
)

// BlockerFromRound is the review of a task from which only a blocker sends it back, which what
// is hard() then is: every should is a follow-up, so the rounds end.
const BlockerFromRound = 2

// RegressionLabel starts the text of a point when the change loses something that worked.
const RegressionLabel = "Regression:"

// checkLikelihood checks the likelihood and the harm of a finding when it has them.
func (p *ReviewPoint) checkLikelihood() error {
	p.Likelihood, p.Harm = strings.TrimSpace(p.Likelihood), strings.TrimSpace(p.Harm)
	switch p.Harm {
	case "", HarmDataLoss, HarmSecurity, HarmBrokenMain, HarmUnreviewedShip:
	default:
		return fmt.Errorf("harm must be data_loss, security, broken_main or unreviewed_ship, or left out")
	}
	switch p.Likelihood {
	case LikelyNow, LikelySometimes, LikelyTheoretical:
		return nil
	case "":
		return nil // RequireLikelihood asks for it where a reviewer can give it
	}
	return fmt.Errorf("likelihood must be now (prod hits it today, or a test or log shows it), sometimes (a real but uncommon condition such as a retry or a restart) or theoretical (an order or input nobody has seen); say the steps that lead there in what")
}

// RequireLikelihood refuses a point without a likelihood, a nit too. The review_task
// tool asks it of every reviewer, and the hub of the checker of a runner that rates;
// Normalize does not, so verdicts stored before the field existed and those of older
// runners still pass.
func (r *Review) RequireLikelihood() error {
	for name, list := range map[string][]ReviewPoint{"point": r.Points, "follow_up": r.FollowUps} {
		for i, p := range list {
			if strings.TrimSpace(p.Likelihood) == "" {
				return fmt.Errorf("%s %d: likelihood is required: now (prod hits it today, or a test or log shows it), sometimes (a real but uncommon condition such as a retry or a restart) or theoretical (an order or input nobody has seen); say the steps that lead there in what. Nothing was stored", name, i+1)
			}
		}
	}
	return nil
}

// hard: it is lost data, a security hole, a broken main, a merge or deploy without an
// ok, or a regression, which send a task back at any likelihood and in any round.
func (p *ReviewPoint) hard() bool {
	return p.Harm != "" || strings.HasPrefix(p.What, RegressionLabel)
}

// sendsBackIn reports whether the finding has to be fixed in review number round of the task.
// An unrated point (an older runner or record) keeps the rule from before: see keepsBack.
func (p *ReviewPoint) sendsBackIn(round int) bool {
	switch {
	case p.hard(): // lost data or a regression is no nit, whatever it is called
		return true
	case p.Severity == SeverityNit, p.NewCase, p.lateShould(round):
		return false
	case p.Likelihood == "":
		return p.sendsBack()
	}
	// Also a point that is still open: a rare one stays a follow-up, as the first time.
	return p.Likelihood == LikelyNow
}

// lateShould: a should that came too late to send the task back.
func (p *ReviewPoint) lateShould(round int) bool {
	return round >= BlockerFromRound && p.Severity == SeverityShould && !p.hard()
}

// keepsBack: the point holds a back. An unrated blocker or should did so before
// likelihood existed, also when an ok could have it.
func (p *ReviewPoint) keepsBack(round int) bool {
	if p.Likelihood == "" && !p.NewCase {
		return p.Severity != SeverityNit && !p.lateShould(round)
	}
	return p.sendsBackIn(round)
}

// sendsBack is the older and stricter test that the verdict of another reviewer and
// the order of points in a brief still use: a blocker, or a point above a nit that an
// earlier back named and that is still open, or a hard one.
func (p *ReviewPoint) sendsBack() bool {
	return p.Severity == SeverityBlocker || p.Unfixed && p.Severity != SeverityNit || p.hard()
}

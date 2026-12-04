package agent

import (
	"context"
	"time"

	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
)

// load reads the guardrails and queue depths. It never changes provider state.
func (a *Agent) load(ctx context.Context, s *State) (*State, error) {
	icp, _, _, sending, _, err := a.Store.Settings(ctx)
	if err != nil {
		return s, err
	}
	now := a.now()
	s.Paused = sending.Paused
	s.Quiet = mail.QuietHours(now, sending.QuietStart, sending.QuietEnd, sending.Timezone)
	s.ICPReady = len(icp.Industries) > 0
	if sending.MaxCredits > 0 {
		a.MaxCredits = sending.MaxCredits
	}
	s.Enrichable = a.People != nil

	due, _ := a.Store.DueApproved(ctx, 1)
	s.Due = len(due)
	s.ToWrite = a.Store.CountProspectsToWrite(ctx, sending.CatchAll)
	counts := a.Store.CompanyCounts(ctx)
	s.ToProfile = counts["new"]
	s.ToEnrich = counts["profiled"]

	mailboxes, _ := a.Store.ListMailboxes(ctx)
	for _, mb := range mailboxes {
		last := store.ParseStamp(a.Store.LastPoll(ctx, mb.ID))
		if last.IsZero() || now.Sub(last) > 5*time.Minute {
			s.PollDue = true
			break
		}
	}

	// Discovery runs when a manual job is queued, or when the ICP is ready and
	// the pipeline drained for six hours.
	lastDiscover := store.ParseStamp(settingString(ctx, a, "last_discover"))
	s.Discover = a.Store.HasActiveJob(ctx, "discover", "") ||
		(s.ICPReady && s.ToProfile == 0 && s.ToEnrich == 0 && s.ToWrite == 0 && s.Due == 0 &&
			(lastDiscover.IsZero() || now.Sub(lastDiscover) > 6*time.Hour))
	return s, nil
}

func settingString(ctx context.Context, a *Agent, key string) string {
	var v string
	_ = a.Store.GetSetting(ctx, key, &v)
	return v
}

// decide applies the priority order from the contract.
func (a *Agent) decide(_ context.Context, s *State) (*State, error) {
	switch {
	case s.Paused:
		s.Action = ActionIdle
		s.Reason = "paused by the operator"
	case s.Quiet:
		s.Action = ActionIdle
		s.Reason = "quiet hours"
	case s.Due > 0:
		s.Action = ActionSend
	case s.PollDue:
		s.Action = ActionPoll
	case s.ToWrite > 0:
		s.Action = ActionWrite
	case s.ToEnrich > 0 && s.Enrichable:
		s.Action = ActionEnrich
	case s.ToProfile > 0:
		s.Action = ActionProfile
	case s.Discover:
		s.Action = ActionDiscover
	default:
		s.Action = ActionIdle
		if !s.ICPReady {
			s.Reason = "ICP is empty — finish setup"
		} else if s.ToEnrich > 0 && !s.Enrichable {
			s.Reason = "enrich provider not configured"
		} else {
			s.Reason = "no work due"
		}
	}
	return s, nil
}

// idle records why nothing ran.
func (a *Agent) idle(ctx context.Context, s *State) (*State, error) {
	if s.Reason == "" {
		s.Reason = "no work due"
	}
	a.logEvent(ctx, "idle", s.Reason, false)
	s.Result = s.Reason
	return s, nil
}

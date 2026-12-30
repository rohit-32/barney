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
	s.Enrichable = peopleAvailable(a.People)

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

	// Discovery runs when a manual job is due, or when the ICP is ready and
	// the pipeline drained for six hours. A manual job that is merely active
	// (waiting out a retry backoff, or scheduled ahead) suppresses the
	// automatic path so its timing is honoured.
	lastDiscover := store.ParseStamp(settingString(ctx, a, "last_discover"))
	manualDue := a.Store.HasDueJob(ctx, "discover", "")
	manualPending := a.Store.HasActiveJob(ctx, "discover", "")
	s.Discover = manualDue ||
		(!manualPending && s.ICPReady && s.ToProfile == 0 && s.ToEnrich == 0 && s.ToWrite == 0 && s.Due == 0 &&
			(lastDiscover.IsZero() || now.Sub(lastDiscover) > 6*time.Hour))
	return s, nil
}

func settingString(ctx context.Context, a *Agent, key string) string {
	var v string
	_ = a.Store.GetSetting(ctx, key, &v)
	return v
}

// otherWorkDue reports whether a non-send, non-poll action is waiting.
func (s *State) otherWorkDue() bool {
	return s.ToWrite > 0 || (s.ToEnrich > 0 && s.Enrichable) || s.ToProfile > 0 || s.Discover
}

// decide applies the priority order from the contract.
func (a *Agent) decide(ctx context.Context, s *State) (*State, error) {
	last := settingString(ctx, a, "last_action")
	switch {
	case s.Paused:
		s.Action = ActionIdle
		s.Reason = "paused by the operator"
	case s.Quiet:
		s.Action = ActionIdle
		s.Reason = "quiet hours"
	case s.Due > 0:
		s.Action = ActionSend
	// Poll is due every heartbeat whenever mailboxes exist (heartbeat is
	// longer than the 5-minute freshness window). Give other waiting work the
	// next slot instead of letting poll preempt it forever.
	case s.PollDue && !(last == ActionPoll && s.otherWorkDue()):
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

// idle records why nothing ran. Repeats of the same reason are suppressed so a
// 15-minute heartbeat does not flood the activity feed.
func (a *Agent) idle(ctx context.Context, s *State) (*State, error) {
	if s.Reason == "" {
		s.Reason = "no work due"
	}
	a.noteOnce(ctx, "idle", s.Reason)
	s.Result = s.Reason
	return s, nil
}

// noteOnce writes an event only when the note differs from the last one stored
// under key.
func (a *Agent) noteOnce(ctx context.Context, key, text string) {
	settingKey := "note:" + key
	var last string
	_ = a.Store.GetSetting(ctx, settingKey, &last)
	if last == text {
		return
	}
	_ = a.Store.SetSetting(ctx, settingKey, text)
	a.logEvent(ctx, key, text, false)
}

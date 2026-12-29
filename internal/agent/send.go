package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
)

// send claims approved rows only and applies warmup, caps and the send window.
func (a *Agent) send(ctx context.Context, s *State) (*State, error) {
	_, _, _, sending, _, _ := a.Store.Settings(ctx)
	if a.Mail == nil {
		s.Reason = "send: no mail service"
		s.Result = s.Reason
		a.logEvent(ctx, "send", s.Reason, false)
		return s, nil
	}
	due, err := a.Store.DueApproved(ctx, 20)
	if err != nil {
		return s, err
	}
	if len(due) == 0 {
		s.Result = "nothing approved and due"
		return s, nil
	}
	totalSent, _ := a.Store.DailySendCounts(ctx)
	now := a.now()
	sent, failed, skipped := 0, 0, 0
	for _, row := range due {
		if sending.DailySends > 0 && totalSent >= sending.DailySends {
			skipped++
			continue
		}
		if a.Store.IsSuppressed(ctx, row.Email) {
			_ = a.Store.RejectOutbox(ctx, row.ID)
			skipped++
			continue
		}
		if row.EmailStatus == "risky" && !sending.CatchAll {
			skipped++
			continue
		}
		mb, err := a.Store.PickMailbox(ctx, row.MailboxID)
		if err != nil {
			s.Reason = "send: " + err.Error()
			break
		}
		if !mail.CanSend(now, mb.SendWindow, sending.QuietStart, sending.QuietEnd, mb.Timezone) {
			skipped++
			continue
		}
		day := mail.WarmupDay(store.ParseStamp(mb.WarmupStarted), now)
		if a.Store.SentToday(ctx, mb.ID) >= mail.Allowance(day, mb.DailyCap) {
			skipped++
			continue
		}
		if sending.PerCompanyDay > 0 && row.CompanyID != "" &&
			a.Store.SentTodayDomain(ctx, row.CompanyID) >= sending.PerCompanyDay {
			skipped++
			continue
		}
		claimed, err := a.Store.ClaimSend(ctx, row.ID)
		if err != nil || !claimed {
			continue
		}
		msg := mail.Message{
			From:    mb.Email,
			To:      row.Email,
			Subject: row.Subject,
			Body:    row.Body,
		}
		if footer := complianceFooter(sending); footer != "" {
			msg.Body = strings.TrimRight(row.Body, "\n") + "\n\n" + footer
		}
		if row.Step > 1 {
			if thread := a.Store.LastSentThread(ctx, row.ProspectID); thread != "" {
				msg.InReplyTo = thread
				msg.References = thread
			}
		}
		if row.InReplyTo != "" {
			msg.InReplyTo = row.InReplyTo
			msg.References = row.InReplyTo
		}
		threadID, err := a.Mail.Send(ctx, mb, msg)
		if err != nil {
			_ = a.Store.MarkSendFailed(ctx, row.ID, err.Error())
			a.logEvent(ctx, "send", "failed to "+row.Email+": "+err.Error(), false)
			failed++
			continue
		}
		_ = a.Store.MarkSent(ctx, row.ID, mb.ID, threadID)
		a.logEvent(ctx, "send", fmt.Sprintf("sent step %d to %s from %s", row.Step, row.Email, mb.Email), false)
		sent++
		totalSent++
	}
	summary := fmt.Sprintf("%d sent · %d failed · %d skipped", sent, failed, skipped)
	s.Sent = sent
	s.Result = summary
	if sent+failed > 0 {
		a.logEvent(ctx, "send", summary, false)
	}
	if sent == 0 && failed == 0 && skipped > 0 {
		s.Reason = "send window or caps — " + summary
	}
	return s, nil
}

// complianceFooter renders the opt-out and postal lines appended to every cold
// email. Empty lines are omitted; no footer is added when both are blank.
func complianceFooter(sending store.Sending) string {
	parts := make([]string, 0, 2)
	if v := strings.TrimSpace(sending.OptOut); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(sending.PostalAddress); v != "" {
		parts = append(parts, v)
	}
	if len(parts) == 0 {
		return ""
	}
	return "--\n" + strings.Join(parts, "\n")
}

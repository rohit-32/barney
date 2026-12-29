package agent

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"github.com/oc-products/barney/internal/domain"
	mailpkg "github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
)

// poll reads every mailbox, classifies replies/bounces/opt-outs, cancels the
// company's pending steps and drafts exactly one reply for approval.
func (a *Agent) poll(ctx context.Context, s *State) (*State, error) {
	if a.Poller == nil {
		s.Reason = "poll: no mail service"
		s.Result = s.Reason
		a.logEvent(ctx, "poll", s.Reason, false)
		return s, nil
	}
	_, offers, _, sending, _, _ := a.Store.Settings(ctx)
	mailboxes, err := a.Store.ListMailboxes(ctx)
	if err != nil {
		return s, err
	}
	if len(mailboxes) == 0 {
		s.Result = "no mailboxes"
		return s, nil
	}
	now := a.now()
	replies, optouts, bounces := 0, 0, 0
	for _, mb := range mailboxes {
		since := store.ParseStamp(a.Store.LastPoll(ctx, mb.ID))
		if since.IsZero() {
			since = now.AddDate(0, 0, -3)
		}
		msgs, err := a.Poller.Poll(ctx, mb, since)
		if err != nil {
			a.logEvent(ctx, "poll", mb.Email+": "+err.Error(), false)
			continue
		}
		for _, m := range msgs {
			from := extractAddress(m.From)
			if from == "" {
				continue
			}
			kind, intent := mailpkg.Classify(from, m.Subject, m.Body)
			p, _ := a.Store.ProspectByEmail(ctx, from)
			in := store.Inbound{
				ProspectID: p.ID, CompanyID: p.CompanyID, From: from,
				Subject: m.Subject, Body: m.Body, Kind: kind,
				InternetMessageID: firstNonEmptyStr(m.MessageID, "in-"+from+"-"+m.At.Format(store.TimeFormat)),
				ReceivedAt:        m.At.Format(store.TimeFormat),
			}
			inserted, err := a.Store.InsertInbound(ctx, in)
			if err != nil || !inserted {
				continue
			}
			switch kind {
			case "bounce":
				bounces++
				a.handleBounce(ctx, p, sending.BounceKill)
			case "optout":
				optouts++
				a.handleOptOut(ctx, p, from, sending.StopOnReply)
			default:
				replies++
				a.handleReply(ctx, p, in, offers, intent, sending.StopOnReply)
			}
		}
		a.Store.SetLastPoll(ctx, mb.ID, now.Format(store.TimeFormat))
	}
	summary := fmt.Sprintf("%d replies · %d opt-outs · %d bounces", replies, optouts, bounces)
	s.Replies = replies
	s.Result = summary
	if replies+optouts+bounces > 0 {
		a.logEvent(ctx, "poll", summary, replies > 0)
	}
	return s, nil
}

func (a *Agent) handleReply(ctx context.Context, p store.Prospect, in store.Inbound, offers []store.Offer, intent string, stopOnReply bool) {
	if p.ID == "" {
		a.logEvent(ctx, "reply", "unmatched reply from "+in.From, true)
		return
	}
	convID, err := a.Store.UpsertConversation(ctx, p.ID, p.CompanyID, intent, "needs_you")
	if err != nil {
		return
	}
	if stopOnReply {
		_, _ = a.Store.CancelPendingSteps(ctx, p.CompanyID)
	}
	_ = a.Store.SetConversationStatus(ctx, convID, "needs_you")
	_ = a.Store.MarkProspectStatus(ctx, p.ID, "replied")
	if a.Store.HasReplyDraft(ctx, p.ID) {
		a.logEvent(ctx, "reply", p.Name+" replied · "+intent+" · draft already waiting", true)
		return
	}
	company, _ := a.Store.CompanyByID(ctx, p.CompanyID)
	offer := store.Offer{}
	if len(offers) > 0 {
		offer = offers[0]
	}
	last, _ := a.Store.LastSentForProspect(ctx, p.ID)
	body := ""
	if a.Writer != nil {
		body, _ = a.Writer.WriteReply(ctx, ReplyInput{
			Company: company, Prospect: p, Offer: offer, Inbound: in, LastSent: last,
		})
	}
	if strings.TrimSpace(body) == "" {
		body = FallbackReply(ReplyInput{Company: company, Prospect: p, Offer: offer, Inbound: in})
	}
	mailboxID := a.Store.LastSentMailbox(ctx, p.ID)
	nextStep := a.Store.NextStep(ctx, p.ID)
	_, _, err = a.Store.InsertDraft(ctx, store.Draft{
		ProspectID: p.ID, MailboxID: mailboxID, Step: nextStep,
		Subject: replySubject(in.Subject), Body: body, Status: "draft",
		SendAt: a.now().Format(store.TimeFormat), Kind: "reply",
		ThreadID: last.ThreadID, InReplyTo: last.ThreadID,
	})
	if err == nil {
		a.logEvent(ctx, "reply", p.Name+" replied · "+intent+" · reply drafted", true)
	}
}

func (a *Agent) handleOptOut(ctx context.Context, p store.Prospect, from string, stopOnReply bool) {
	_ = a.Store.AddSuppression(ctx, from, "email", "opt-out", "inbound")
	if d := domain.DomainOf(from); d != "" {
		_ = a.Store.AddSuppression(ctx, d, "domain", "opt-out", "inbound")
	}
	if p.ID != "" {
		if stopOnReply {
			_, _ = a.Store.CancelPendingSteps(ctx, p.CompanyID)
		}
		if id := conversationID(ctx, a, p.ID); id != "" {
			_ = a.Store.SetConversationStatus(ctx, id, "closed")
		}
		_ = a.Store.MarkProspectStatus(ctx, p.ID, "closed")
	}
	a.logEvent(ctx, "optout", "opt-out recorded · "+from, true)
}

func (a *Agent) handleBounce(ctx context.Context, p store.Prospect, killSwitch float64) {
	if p.ID == "" {
		a.logEvent(ctx, "bounce", "unmatched bounce", false)
		return
	}
	_ = a.Store.MarkProspectStatus(ctx, p.ID, "invalid")
	sent, bounced := a.Store.BounceCounts(ctx, p.CompanyID)
	if sent > 0 && killSwitch > 0 {
		rate := float64(bounced) / float64(sent) * 100
		if rate >= killSwitch {
			c, _ := a.Store.CompanyByID(ctx, p.CompanyID)
			_ = a.Store.AddSuppression(ctx, c.Domain, "domain", fmt.Sprintf("bounce (%.1f%% domain rate)", rate), "sender")
			_ = a.Store.SetCompanyStatus(ctx, p.CompanyID, "excluded", "bounce rate")
			_, _ = a.Store.CancelPendingSteps(ctx, p.CompanyID)
			a.logEvent(ctx, "bounce", fmt.Sprintf("%s suppressed · %.1f%% bounces", c.Domain, rate), true)
			return
		}
	}
	a.logEvent(ctx, "bounce", p.Email+" bounced", false)
}

func conversationID(ctx context.Context, a *Agent, prospectID string) string {
	convs, err := a.Store.Conversations(ctx)
	if err != nil {
		return ""
	}
	for _, c := range convs {
		if c.ProspectID == prospectID {
			return c.ID
		}
	}
	return ""
}

func replySubject(subject string) string {
	s := strings.TrimSpace(subject)
	for strings.HasPrefix(strings.ToLower(s), "re:") {
		s = strings.TrimSpace(s[3:])
	}
	if s == "" {
		s = "your reply"
	}
	return "Re: " + s
}

func extractAddress(from string) string {
	from = strings.TrimSpace(from)
	if addr, err := mail.ParseAddress(from); err == nil {
		return domain.NormalizeEmail(addr.Address)
	}
	if i := strings.LastIndex(from, "<"); i >= 0 {
		from = strings.TrimSuffix(from[i+1:], ">")
	}
	return domain.NormalizeEmail(from)
}

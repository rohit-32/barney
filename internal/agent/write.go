package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/store"
)

// write picks exactly one hook, asks the writer for a three-step sequence and
// stores every step as a draft. Nothing here can send.
func (a *Agent) write(ctx context.Context, s *State) (*State, error) {
	icp, offers, _, sending, product, _ := a.Store.Settings(ctx)
	prospects, err := a.Store.ProspectsToWrite(ctx, 5, sending.CatchAll)
	if err != nil {
		return s, err
	}
	if len(prospects) == 0 {
		s.Result = "no prospects waiting"
		return s, nil
	}
	enabled := enabledOffers(offers)
	if len(enabled) == 0 {
		msg := "write: no enabled offer"
		a.logEvent(ctx, "write", msg, true)
		s.Reason = msg
		s.Result = msg
		return s, nil
	}
	drafted := 0
	now := a.now()
	for _, p := range prospects {
		// Legacy rows imported before the decision-maker gate still exist.
		// Never draft for a non-matching title; retire the row instead.
		if !titleMatches(p.Title, decisionTitles(icp.Titles, 0)) {
			_ = a.Store.MarkProspectStatus(ctx, p.ID, "wrong_title")
			continue
		}
		company, err := a.Store.CompanyByID(ctx, p.CompanyID)
		if err != nil {
			continue
		}
		obs, _ := a.Store.Observations(ctx, p.CompanyID)
		signal, ok := BestSignal(obs, now)
		if !ok {
			_ = a.Store.MarkProspectStatus(ctx, p.ID, "no_signal")
			continue
		}
		offer, ok := pickOffer(enabled, signal)
		if !ok {
			continue
		}
		tpl, err := a.ensureTemplate(ctx, offer, signal)
		if err != nil {
			continue
		}
		steps, err := a.Writer.WriteSequence(ctx, WriteInput{
			Company: company, Prospect: p, Offer: offer, Signal: signal,
			Template: tpl, Product: product,
		})
		if err != nil || len(steps) == 0 {
			continue
		}
		campaignID, err := a.Store.EnsureCampaign(ctx, tpl.ID)
		if err != nil {
			continue
		}
		// Drafts exist for this campaign now, so the sequence is genuinely running.
		if err := a.Store.SetCampaignStatus(ctx, campaignID, "active"); err != nil {
			continue
		}
		hook := signal.Code
		if signal.Value != "" {
			hook += " — " + signal.Value
		}
		for i, step := range steps {
			if i >= 3 {
				break
			}
			hours := step.DelayHours
			if i > 0 && hours <= 0 {
				hours = i * 72
			}
			sendAt := now.Add(time.Duration(hours) * time.Hour)
			_, created, err := a.Store.InsertDraft(ctx, store.Draft{
				ProspectID: p.ID,
				CampaignID: campaignID,
				Step:       i + 1,
				Subject:    renderTags(step.Subject, p, company),
				Body:       renderTags(step.Body, p, company),
				Status:     "draft",
				SendAt:     sendAt.Format(store.TimeFormat),
				Kind:       "cold",
				SignalCode: signal.Code,
				Score:      p.Score,
			})
			if err != nil {
				break
			}
			if created {
				drafted++
			}
		}
		_ = a.Store.MarkProspectStatus(ctx, p.ID, "queued")
		a.logEvent(ctx, "write", fmt.Sprintf("%s · %s · draft sequence", p.Company, signal.Code), false)
	}
	s.Result = fmt.Sprintf("%d drafts", drafted)
	return s, nil
}

// ensureTemplate returns the sequence row for an offer, creating a placeholder
// one on first use. The placeholder is never what the writer copies from: each
// prospect gets fresh copy.
func (a *Agent) ensureTemplate(ctx context.Context, offer store.Offer, signal store.Observation) (store.Template, error) {
	if t, err := a.Store.TemplateForOffer(ctx, offer.ID); err == nil {
		return t, nil
	}
	steps := FallbackSequence(WriteInput{Offer: offer, Signal: signal})
	id, err := a.Store.InsertTemplate(ctx, offer.Name, offer.ID, steps)
	if err != nil {
		return store.Template{}, err
	}
	return a.Store.GetTemplate(ctx, id)
}

func enabledOffers(offers []store.Offer) []store.Offer {
	var out []store.Offer
	for _, o := range offers {
		if o.On {
			out = append(out, o)
		}
	}
	return out
}

func pickOffer(offers []store.Offer, signal store.Observation) (store.Offer, bool) {
	for _, o := range offers {
		if strings.Contains(strings.ToUpper(o.Signal), signal.Code) {
			return o, true
		}
	}
	if len(offers) > 0 {
		return offers[0], true
	}
	return store.Offer{}, false
}

// RenderTags resolves the supported merge tags.
func RenderTags(s string, p store.Prospect, c store.Company) string { return renderTags(s, p, c) }

func renderTags(s string, p store.Prospect, c store.Company) string {
	first := firstName(p.Name)
	replacer := strings.NewReplacer(
		"{{first_name}}", first,
		"{{company}}", c.Name,
		"{{company_name}}", c.Name,
		"{{domain}}", c.Domain,
		"{{title}}", p.Title,
	)
	return replacer.Replace(s)
}

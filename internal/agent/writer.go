package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/store"
)

// WriteInput is the full brief for one sequence.
type WriteInput struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Signal   store.Observation
	Template store.Template
	Product  string
}

// ReplyInput is the brief for an inbound reply draft.
type ReplyInput struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Inbound  store.Inbound
	LastSent store.OutboxRow
}

// ModelWriter asks a model for copy and falls back to deterministic templates
// on any error, so the pipeline never stalls on an API outage.
type ModelWriter struct {
	Client llm.Client
}

// NewWriter returns a writer; a nil client is the fallback writer.
func NewWriter(client llm.Client) Writer {
	return &ModelWriter{Client: client}
}

const sequenceSystem = `You write cold email for a small, senior engineering studio.
Rules: plain text only, no links, no images, no markdown. One signal hook per email,
taken from the brief and never invented. Under 120 words per email. Exactly three
steps: first contact, follow-up, and a polite close. Never claim clients or results
that are not in the brief. Use {{first_name}} as the only merge tag.
Return JSON only, shaped like:
[{"delay_hours":0,"subject":"...","body":"..."},
 {"delay_hours":72,"subject":"...","body":"..."},
 {"delay_hours":168,"subject":"...","body":"..."}]`

// WriteSequence asks the model, then validates the shape.
func (w *ModelWriter) WriteSequence(ctx context.Context, in WriteInput) ([]store.TemplateStep, error) {
	fallback := FallbackSequence(in)
	if w == nil || w.Client == nil {
		return fallback, nil
	}
	user := fmt.Sprintf(`Company: %s (%s, %s, %d employees)
Person: %s, %s
Offer: %s
Angle: %s
Proof: %s
Ask: %s
Signal: %s — %s
What we sell: %s
Write the three-step sequence.`,
		in.Company.Name, in.Company.Domain, in.Company.Geo, in.Company.Size,
		in.Prospect.Name, in.Prospect.Title,
		in.Offer.Name, in.Offer.Angle, in.Offer.Proof, in.Offer.CTA,
		in.Signal.Code, in.Signal.Value, in.Product)
	raw, err := w.Client.Complete(ctx, sequenceSystem, user)
	if err != nil {
		return fallback, nil
	}
	steps := parseSteps(raw)
	if len(steps) < 2 {
		return fallback, nil
	}
	return steps, nil
}

func parseSteps(raw string) []store.TemplateStep {
	body := llm.JSON(raw)
	var asArray []struct {
		DelayHours int    `json:"delay_hours"`
		Subject    string `json:"subject"`
		Body       string `json:"body"`
	}
	if err := json.Unmarshal([]byte(body), &asArray); err != nil {
		var wrapper struct {
			Steps []struct {
				DelayHours int    `json:"delay_hours"`
				Subject    string `json:"subject"`
				Body       string `json:"body"`
			} `json:"steps"`
		}
		if err := json.Unmarshal([]byte(body), &wrapper); err != nil {
			return nil
		}
		asArray = wrapper.Steps
	}
	out := make([]store.TemplateStep, 0, len(asArray))
	for i, s := range asArray {
		if strings.TrimSpace(s.Subject) == "" || strings.TrimSpace(s.Body) == "" {
			continue
		}
		hours := s.DelayHours
		if hours <= 0 && i > 0 {
			hours = i * 72
		}
		out = append(out, store.TemplateStep{
			Delay:      dayLabel(hours),
			DelayHours: hours,
			Subject:    cleanup(s.Subject),
			Body:       cleanup(s.Body),
		})
	}
	return out
}

// FallbackSequence builds a usable three-step sequence with no model.
func FallbackSequence(in WriteInput) []store.TemplateStep {
	first := firstName(in.Prospect.Name)
	hook := in.Signal.Value
	if hook == "" {
		hook = strings.ReplaceAll(in.Signal.Code, "_", " ")
	}
	subject := "quick one on " + strings.ToLower(in.Company.Name)
	if in.Signal.Code == "HIRING_ROLE" {
		subject = "the engineering hire"
	}
	if in.Signal.Code == "AI_BUILT_APP" || in.Signal.Code == "TECH_STACK" {
		subject = "built with " + strings.ToLower(in.Signal.Value)
		subject = strings.TrimSpace(subject)
		if len(subject) < 8 {
			subject = "your stack — quick one"
		}
	}
	two := in.Offer.Proof
	if two == "" {
		two = "One recent build went from stalled to released without a rewrite."
	}
	return []store.TemplateStep{
		{
			Delay: "Day 0", DelayHours: 0,
			Subject: subject,
			Body:    fmt.Sprintf("%s — %s.\n\n%s\n\n%s\n\n%s?", first, hook, in.Offer.Angle, in.Offer.Proof, in.Offer.CTA),
		},
		{
			Delay: "Day 3", DelayHours: 72,
			Subject: "one thing we shipped",
			Body: fmt.Sprintf("%s — one thing worth adding: %s\n\nHappy to send the shape of it if useful.",
				first, two),
		},
		{
			Delay: "Day 7", DelayHours: 168,
			Subject: "leave it here",
			Body:    "Leaving it here. If the timing changes, my door is open.",
		},
	}
}

const replySystem = `You draft a reply in a cold-email thread. Plain text, no links,
no markdown, under 120 words. Answer the person's actual question, use only facts
from the brief, and end with one concrete next step. Never claim a call is booked.`

// WriteReply drafts a reply to an inbound message.
func (w *ModelWriter) WriteReply(ctx context.Context, in ReplyInput) (string, error) {
	fallback := FallbackReply(in)
	if w == nil || w.Client == nil {
		return fallback, nil
	}
	user := fmt.Sprintf(`Person: %s, %s at %s
They wrote: %s

Our offer: %s
Proof we can cite: %s
Ask: %s
Write the reply.`, in.Prospect.Name, in.Prospect.Title, in.Company.Name,
		truncate(in.Inbound.Body, 1500), in.Offer.Angle, in.Offer.Proof, in.Offer.CTA)
	raw, err := w.Client.Complete(ctx, replySystem, user)
	if err != nil {
		return fallback, nil
	}
	raw = cleanup(raw)
	if len(strings.TrimSpace(raw)) < 20 {
		return fallback, nil
	}
	return raw, nil
}

// FallbackReply is the deterministic reply.
func FallbackReply(in ReplyInput) string {
	first := firstName(in.Prospect.Name)
	return fmt.Sprintf("%s — thanks for getting back to me.\n\n%s\n\nIf it helps, the next step is a 30-minute call: I'll bring the two or three things I'd look at first, and you can tell me if it's worth a second one.\n\nWant to put something on the calendar?", first, in.Offer.Proof)
}

func firstName(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return "there"
	}
	return fields[0]
}

func dayLabel(hours int) string {
	if hours <= 0 {
		return "Day 0"
	}
	return fmt.Sprintf("Day %d", hours/24)
}

func cleanup(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "**", "")
	return s
}

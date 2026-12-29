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
taken from the brief and never invented. Under 120 words per email. Exactly three steps:
first contact, follow-up with new value (do not repeat the first proof), and a polite close.
Never claim clients or results that are not in the brief. Use {{first_name}} as the only
merge tag and reference the company specifically.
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
Signal evidence: %s
What we sell: %s
Write the three-step sequence.`,
		in.Company.Name, in.Company.Domain, in.Company.Geo, in.Company.Size,
		in.Prospect.Name, in.Prospect.Title,
		in.Offer.Name, in.Offer.Angle, in.Offer.Proof, in.Offer.CTA,
		in.Signal.Code, in.Signal.Value, in.Signal.Evidence, in.Product)
	raw, err := w.Client.Complete(ctx, sequenceSystem, user)
	if err != nil {
		return fallback, nil
	}
	steps := parseSteps(raw)
	if len(steps) != 3 || !usableSequence(steps) {
		return fallback, nil
	}
	return steps, nil
}

// usableSequence enforces the writer contract so a malformed model reply does
// not reach drafts: three plain-text emails, one merge tag, under 120 words.
func usableSequence(steps []store.TemplateStep) bool {
	hasTag := false
	for i, s := range steps {
		if strings.TrimSpace(s.Subject) == "" || strings.TrimSpace(s.Body) == "" {
			return false
		}
		if len(s.Subject) > 80 {
			return false
		}
		if len(strings.Fields(s.Body)) > 120 {
			return false
		}
		lower := strings.ToLower(s.Body)
		if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") || strings.Contains(lower, "**") {
			return false
		}
		if !validMergeTags(s.Subject) || !validMergeTags(s.Body) {
			return false
		}
		if strings.Contains(s.Body, "{{first_name}}") {
			hasTag = true
		}
		if i > 0 && s.DelayHours <= 0 {
			return false
		}
	}
	return hasTag
}

func validMergeTags(s string) bool {
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			return true
		}
		j := strings.Index(s[i:], "}}")
		if j < 0 {
			return false
		}
		tag := s[i : i+j+2]
		switch tag {
		case "{{first_name}}", "{{company}}", "{{company_name}}", "{{domain}}", "{{title}}":
		default:
			return false
		}
		s = s[i+j+2:]
	}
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

// FallbackSequence builds a usable three-step sequence with no model. Bodies
// stay template-safe: first name and company use merge tags when the caller
// did not supply a concrete prospect/company.
func FallbackSequence(in WriteInput) []store.TemplateStep {
	company := strings.TrimSpace(in.Company.Name)
	if company == "" {
		company = "{{company}}"
	}
	product := strings.TrimSpace(in.Product)
	if product == "" {
		product = "senior engineering capacity, fixed scope"
	}
	hook := strings.TrimSpace(in.Signal.Value)
	if hook == "" {
		hook = strings.ReplaceAll(in.Signal.Code, "_", " ")
	}
	subject := sequenceSubject(in, company)
	followSubject := "following up on " + company
	closeSubject := "closing the loop"
	followSubject = truncateSubject(followSubject)
	subject = truncateSubject(subject)

	return []store.TemplateStep{
		{
			Delay: "Day 0", DelayHours: 0,
			Subject: subject,
			Body: fmt.Sprintf("{{first_name}} — %s.\n\n%s\n\nWe help %s with %s. %s\n\n%s?",
				hook, in.Offer.Angle, company, product, in.Offer.Proof, in.Offer.CTA),
		},
		{
			Delay: "Day 3", DelayHours: 72,
			Subject: followSubject,
			Body: fmt.Sprintf("{{first_name}} — circling back on %s. If it helps, I can share a short plan for %s and how we handle %s. Worth a look?",
				company, in.Offer.Name, product),
		},
		{
			Delay: "Day 7", DelayHours: 168,
			Subject: closeSubject,
			Body:    fmt.Sprintf("Leaving it here. If the timing changes for %s, just reply and I will send the details.", company),
		},
	}
}

func sequenceSubject(in WriteInput, company string) string {
	lowerCompany := strings.ToLower(strings.TrimSpace(company))
	value := strings.ToLower(strings.TrimSpace(in.Signal.Value))
	switch strings.ToUpper(strings.TrimSpace(in.Signal.Code)) {
	case "HIRING_ROLE":
		return "the engineering hire at " + lowerCompany
	case "AI_BUILT_APP", "TECH_STACK":
		if value != "" && len([]rune(value)) <= 28 {
			return "built with " + value + " at " + lowerCompany
		}
		return "your stack at " + lowerCompany
	case "NO_SCHEMA_MARKUP":
		return "schema gap on " + lowerCompany
	case "INCUMBENT_AGENCY":
		return "delivery capacity for " + lowerCompany
	default:
		return "question for " + lowerCompany
	}
}

func truncateSubject(s string) string {
	r := []rune(s)
	if len(r) <= 70 {
		return s
	}
	return strings.TrimSpace(string(r[:67])) + "…"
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

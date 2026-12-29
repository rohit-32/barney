package agent

import (
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/store"
)

func TestFallbackSequenceIsTemplateSafeAndPersonalized(t *testing.T) {
	in := WriteInput{
		Company: store.Company{Name: "Acme AI", Domain: "acme.ai"},
		Offer: store.Offer{
			Name:   "AI feature pod",
			Angle:  "A senior pod that ships AI features.",
			Proof:  "Two AI features shipped without headcount.",
			CTA:    "30-minute call",
			Signal: "HIRING_ROLE — role open",
		},
		Signal:  store.Observation{Code: "HIRING_ROLE", Value: "senior backend role open"},
		Product: "integration pods for SaaS teams",
	}
	steps := FallbackSequence(in)
	if len(steps) != 3 {
		t.Fatalf("want 3 steps, got %d", len(steps))
	}
	if steps[0].DelayHours != 0 || steps[1].DelayHours != 72 || steps[2].DelayHours != 168 {
		t.Fatalf("unexpected delays: %+v", steps)
	}
	all := ""
	for _, step := range steps {
		all += " " + step.Subject + " " + step.Body
	}
	if !strings.Contains(all, "{{first_name}}") {
		t.Fatalf("fallback lost the merge tag: %s", all)
	}
	if strings.Contains(strings.ToLower(all), " there ") {
		t.Fatalf("fallback used the literal placeholder: %s", all)
	}
	if !strings.Contains(all, "integration") || !strings.Contains(all, "Acme AI") {
		t.Fatalf("fallback is not grounded in product/company: %s", all)
	}
	if strings.Contains(strings.ToLower(steps[1].Body), strings.ToLower(in.Offer.Proof)) {
		t.Fatalf("follow-up repeats the first proof: %q", steps[1].Body)
	}
	// A template built without a company or prospect still renders safely.
	tpl := FallbackSequence(WriteInput{Offer: in.Offer, Signal: in.Signal, Product: in.Product})
	if !strings.Contains(strings.ToLower(tpl[0].Body), "{{first_name}}") {
		t.Fatalf("template step lost merge tag: %+v", tpl[0])
	}
	if strings.Contains(strings.ToLower(tpl[0].Body), "there") {
		t.Fatalf("template step left placeholder text: %+v", tpl[0])
	}
}

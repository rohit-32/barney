package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/store"
)

func TestWriteSequenceFallsBackWhenModelOutputBreaksContract(t *testing.T) {
	ctx := context.Background()
	in := WriteInput{
		Company:  store.Company{Name: "Acme AI", Domain: "acme.ai"},
		Prospect: store.Prospect{Name: "Ada Lovelace", Title: "CTO"},
		Offer:    store.Offer{Name: "Capacity", Angle: "A senior pod ships features.", Proof: "Two builds shipped.", CTA: "30-minute call"},
		Signal:   store.Observation{Code: "HIRING_ROLE", Value: "senior role open"},
		Product:  "integration pods for SaaS teams",
	}
	long := strings.Repeat("word ", 130)
	for name, reply := range map[string]string{
		"two steps": `[{"delay_hours":0,"subject":"a","body":"Hi {{first_name}}"},{"delay_hours":72,"subject":"b","body":"Follow up"}]`,
		"link":      `[{"delay_hours":0,"subject":"a","body":"Hi {{first_name}} https://x.test"},{"delay_hours":72,"subject":"b","body":"Follow up"},{"delay_hours":168,"subject":"c","body":"Close"}]`,
		"too long":  `[{"delay_hours":0,"subject":"a","body":"Hi {{first_name}} ` + long + `"},{"delay_hours":72,"subject":"b","body":"Follow up"},{"delay_hours":168,"subject":"c","body":"Close"}]`,
		"no tag":    `[{"delay_hours":0,"subject":"a","body":"Hello"},{"delay_hours":72,"subject":"b","body":"Follow up"},{"delay_hours":168,"subject":"c","body":"Close"}]`,
		"bad tag":   `[{"delay_hours":0,"subject":"a","body":"Hi {{first_name}} {{unknown_field}}"},{"delay_hours":72,"subject":"b","body":"Follow up"},{"delay_hours":168,"subject":"c","body":"Close"}]`,
	} {
		writer := NewWriter(&llm.Mock{Response: reply})
		steps, err := writer.WriteSequence(ctx, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(steps) != 3 || !strings.Contains(steps[0].Body, "{{first_name}}") || strings.Contains(steps[0].Body, "https://") {
			t.Fatalf("%s: expected clean fallback, got %+v", name, steps)
		}
	}
}

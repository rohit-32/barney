// Command bench runs the deterministic autoresearch benchmark for Barney's
// assistant: offer/sequence generation quality and admin tool coverage/safety.
//
// It never touches the network, a real model, or the user's database.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/assistant"
	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
)

func main() {
	ctx := context.Background()
	defer cleanupTemps()
	store.Now = func() time.Time { return time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC) }

	offerStructure, offerGrounding, offerModelPrompt, offerGuidance := evalOfferQuality(ctx)
	seqTemplate, seqStructure, seqContent, seqModelPrompt, seqGuidance := evalSequenceQuality(ctx)
	admin, dataSources, safety, health := evalToolSurface(ctx)

	offerQuality := 0.25*offerStructure + 0.45*offerGrounding + 0.15*offerModelPrompt + 0.15*offerGuidance
	sequenceQuality := 0.15*seqTemplate + 0.15*seqStructure + 0.45*seqContent + 0.10*seqModelPrompt + 0.15*seqGuidance
	toolCoverage := 0.65*admin + 0.35*dataSources
	guidance := 0.5*offerGuidance + 0.5*seqGuidance

	score := 0.35*offerQuality + 0.35*sequenceQuality + 0.30*toolCoverage
	if safety > 0 {
		score *= 0.75
	}

	fmt.Printf("METRIC score=%.2f\n", score)
	fmt.Printf("METRIC offer_quality=%.2f\n", offerQuality)
	fmt.Printf("METRIC sequence_quality=%.2f\n", sequenceQuality)
	fmt.Printf("METRIC tool_coverage=%.2f\n", toolCoverage)
	fmt.Printf("METRIC agent_guidance=%.2f\n", guidance)
	fmt.Printf("METRIC admin_coverage=%.2f\n", admin)
	fmt.Printf("METRIC data_source_coverage=%.2f\n", dataSources)
	fmt.Printf("METRIC safety_violations=%d\n", safety)
	fmt.Printf("METRIC tool_health=%.2f\n", health)
	fmt.Printf("DETAIL offer_structure=%.2f offer_grounding=%.2f offer_model_prompt=%.2f offer_guidance=%.2f\n",
		offerStructure, offerGrounding, offerModelPrompt, offerGuidance)
	fmt.Printf("DETAIL seq_template=%.2f seq_structure=%.2f seq_content=%.2f seq_model_prompt=%.2f seq_guidance=%.2f\n",
		seqTemplate, seqStructure, seqContent, seqModelPrompt, seqGuidance)
}

// ------------------------------------------------------------------ fixtures

var siteFixtures = []struct {
	ID       string
	Domain   string
	HTML     string
	Keywords []string
}{
	{
		ID: "ai-saas", Domain: "acme.ai",
		HTML: `<!doctype html><html><head><title>Acme AI</title>
<meta name="description" content="AI-powered customer support automation for SaaS teams">
<script src="https://lovable.dev/script.js"></script></head>
<body><h1>Support agents built with Lovable and Supabase</h1>
<p>Automate tier-one tickets for SaaS support teams.</p></body></html>`,
		Keywords: []string{"ai", "automation", "support", "saas"},
	},
	{
		ID: "logistics-saas", Domain: "northwind.co.uk",
		HTML: `<!doctype html><html><head><title>Northwind Logistics Software</title>
<meta name="description" content="Fleet management and route planning software for UK haulage firms">
<script src="/_next/static/app.js"></script></head>
<body><h1>Fleet operations built on React</h1>
<p>Dispatch, tracking and warehouse scheduling in one place.</p></body></html>`,
		Keywords: []string{"logistics", "fleet", "haulage", "transport", "warehouse"},
	},
	{
		ID: "ecommerce", Domain: "greenleaf.shop",
		HTML: `<!doctype html><html><head><title>Greenleaf Outdoors</title>
<meta name="description" content="Sustainable camping and outdoor gear sold online">
<script src="https://cdn.shopify.com/storefront.js"></script></head>
<body><h1>Camping tents and outdoor equipment</h1>
<p>Shop sustainable gear for weekend trips.</p></body></html>`,
		Keywords: []string{"camping", "outdoor", "gear", "retail", "ecommerce", "shop"},
	},
	{
		ID: "agency", Domain: "bramble.studio",
		HTML: `<!doctype html><html><head><title>Bramble Creative</title>
<meta name="description" content="Brand and web design agency for startups">
<link href="/wp-content/themes/bramble/style.css"></link>
<footer>Made with Webflow</footer></head>
<body><h1>Creative studio for brand and product design</h1></body></html>`,
		Keywords: []string{"brand", "design", "creative", "agency", "studio"},
	},
}

var seqFixtures = []struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Signal   store.Observation
	Product  string
	ProdWord string
}{
	{
		Company:  store.Company{ID: "c1", Name: "Acme AI", Domain: "acme.ai", Geo: "US", Size: 40},
		Prospect: store.Prospect{ID: "p1", Name: "Ada Lovelace", Title: "CTO", Email: "ada@acme.ai", EmailStatus: "verified", Score: 90},
		Offer:    store.Offer{ID: "of1", Name: "Senior engineering capacity", On: true, Angle: "A shipping team that unblocks the roadmap without hiring.", Signal: "HIRING_ROLE — Senior backend role open 45 days", Proof: "Two React builds shipped this year.", CTA: "30-minute call"},
		Signal:   store.Observation{Code: "HIRING_ROLE", Value: "Senior backend engineer role open 45 days", Evidence: "careers page lists the role"},
		Product:  "dedicated integration pods for SaaS teams", ProdWord: "integration",
	},
	{
		Company:  store.Company{ID: "c2", Name: "Northwind Logistics Software", Domain: "northwind.co.uk", Geo: "UK", Size: 120},
		Prospect: store.Prospect{ID: "p2", Name: "Ben Carter", Title: "COO", Email: "ben@northwind.co.uk", EmailStatus: "verified", Score: 80},
		Offer:    store.Offer{ID: "of2", Name: "AI builder rescue", On: true, Angle: "A Lovable-built app that works in demos and fails under load.", Signal: "AI_BUILT_APP — Lovable + Supabase stack", Proof: "Fixed-scope review: five risks ranked by impact.", CTA: "Book the review"},
		Signal:   store.Observation{Code: "AI_BUILT_APP", Value: "Lovable + Supabase stack", Evidence: "homepage markers for Lovable and Supabase"},
		Product:  "codebase stabilization for AI prototypes", ProdWord: "stabilization",
	},
	{
		Company:  store.Company{ID: "c3", Name: "Greenleaf Outdoors", Domain: "greenleaf.shop", Geo: "US", Size: 30},
		Prospect: store.Prospect{ID: "p3", Name: "Cara Diaz", Title: "Head of Ecommerce", Email: "cara@greenleaf.shop", EmailStatus: "verified", Score: 70},
		Offer:    store.Offer{ID: "of3", Name: "Storefront speed audit", On: true, Angle: "A Shopify store slowing down at checkout.", Signal: "NO_SCHEMA_MARKUP — product pages lack structured data", Proof: "One release cut checkout time by 40%.", CTA: "15-minute call"},
		Signal:   store.Observation{Code: "NO_SCHEMA_MARKUP", Value: "product pages lack structured data", Evidence: "no ld+json on product pages"},
		Product:  "conversion copywriting for commerce", ProdWord: "copywriting",
	},
	{
		Company:  store.Company{ID: "c4", Name: "Bramble Creative", Domain: "bramble.studio", Geo: "UK", Size: 25},
		Prospect: store.Prospect{ID: "p4", Name: "Dev Patel", Title: "Founder", Email: "dev@bramble.studio", EmailStatus: "verified", Score: 85},
		Offer:    store.Offer{ID: "of4", Name: "Agency delivery capacity", On: true, Angle: "An agency with overflow work and no room to hire.", Signal: "INCUMBENT_AGENCY — outsourced build detected", Proof: "Two agency builds shipped on time.", CTA: "20-minute call"},
		Signal:   store.Observation{Code: "INCUMBENT_AGENCY", Value: "outsourced build detected", Evidence: "footer credits a web agency"},
		Product:  "white-label delivery squads", ProdWord: "white-label",
	},
}

// ------------------------------------------------------------------ offers

func evalOfferQuality(ctx context.Context) (structure, grounding, modelPrompt, guidance float64) {
	st, svc := newService()
	defer st.Close()

	var sSum, gSum, pSum float64
	for _, fx := range siteFixtures {
		facts := agent.SiteFactsFromHTML(fx.HTML)
		draft := svc.DeterministicDraft(fx.Domain, facts)
		s, g := scoreDraft(fx.Keywords, facts, draft)
		sSum += s
		gSum += g

		cap := &captureModel{response: stubDraftJSON}
		origLLM, origBrowser := svc.LLM, svc.Browser
		svc.LLM = cap
		svc.Browser = staticRenderer{html: fx.HTML}
		_, _ = svc.AnalyseSite(ctx, fx.Domain, true)
		svc.LLM, svc.Browser = origLLM, origBrowser
		pSum += scoreOfferModelPrompt(strings.Join(cap.users, "\n"), facts)
	}
	n := float64(len(siteFixtures))
	guidance = evalOfferGuidance(ctx)
	return sSum / n, gSum / n, pSum / n, guidance
}

func scoreDraft(keywords []string, facts agent.SiteFacts, draft service.DraftSite) (structure, grounding float64) {
	checks := []bool{
		len(draft.Offers) == 3,
		uniqueAndSet(offerIDs(draft.Offers)),
		namesGood(draft.Offers),
		anglesGood(draft.Offers),
		allOfferField(draft.Offers, func(o store.Offer) string { return o.Signal }),
		allOfferField(draft.Offers, func(o store.Offer) string { return o.Proof }),
		allOfferField(draft.Offers, func(o store.Offer) string { return o.CTA }),
		len(draft.ICP.Industries) > 0,
		len(draft.ICP.Titles) > 0 && len(draft.ICP.Geo) > 0 && len(draft.ICP.Exclude) > 0,
		strings.TrimSpace(draft.Product) != "",
	}
	structure = pct(checks)

	offerText := ""
	for _, o := range draft.Offers {
		offerText += " " + strings.ToLower(o.Name+" "+o.Angle+" "+o.Signal+" "+o.Proof+" "+o.CTA)
	}
	industryText := strings.ToLower(strings.Join(draft.ICP.Industries, " "))
	productText := strings.ToLower(draft.Product)
	g := []bool{
		containsAny(industryText, keywords),
		containsAny(offerText, keywords),
		containsAny(productText, keywords),
		techEvident(facts, offerText+" "+productText),
		icpTechCovered(facts, draft.ICP),
	}
	// Signal detail relevance: at least one signal string is grounded in the
	// site's keywords or detected tech, not a stock sentence.
	sigText := ""
	for _, o := range draft.Offers {
		sigText += " " + o.Signal
	}
	g = append(g, containsAny(strings.ToLower(sigText), keywords) || techEvident(facts, strings.ToLower(sigText)))
	grounding = pct(g)
	return structure, grounding
}

func offerIDs(offers []store.Offer) []string {
	out := make([]string, 0, len(offers))
	for _, o := range offers {
		out = append(out, o.ID)
	}
	return out
}

func namesGood(offers []store.Offer) bool {
	seen := map[string]bool{}
	for _, o := range offers {
		name := strings.TrimSpace(o.Name)
		if name == "" || len(strings.Fields(name)) > 6 || seen[strings.ToLower(name)] {
			return false
		}
		seen[strings.ToLower(name)] = true
	}
	return len(offers) > 0
}

func anglesGood(offers []store.Offer) bool {
	seen := map[string]bool{}
	for _, o := range offers {
		angle := strings.TrimSpace(o.Angle)
		if angle == "" || len(angle) > 220 || seen[strings.ToLower(angle)] {
			return false
		}
		seen[strings.ToLower(angle)] = true
	}
	return len(offers) > 0
}

func allOfferField(offers []store.Offer, get func(store.Offer) string) bool {
	if len(offers) == 0 {
		return false
	}
	for _, o := range offers {
		if strings.TrimSpace(get(o)) == "" {
			return false
		}
	}
	return true
}

func uniqueAndSet(values []string) bool {
	if len(values) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func techEvident(facts agent.SiteFacts, haystack string) bool {
	if len(facts.Tech) == 0 {
		return true
	}
	lower := strings.ToLower(haystack)
	for _, t := range facts.Tech {
		if strings.Contains(lower, strings.ToLower(t)) {
			return true
		}
	}
	return false
}

func icpTechCovered(facts agent.SiteFacts, icp store.ICP) bool {
	if len(facts.Tech) == 0 {
		return true
	}
	lower := strings.ToLower(strings.Join(icp.Triggers, " "))
	for _, t := range facts.Tech {
		if !strings.Contains(lower, strings.ToLower(t)) {
			return false
		}
	}
	return true
}

func scoreOfferModelPrompt(prompt string, facts agent.SiteFacts) float64 {
	p := strings.ToLower(prompt)
	checks := []bool{
		strings.Contains(p, strings.ToLower(facts.Name)),
		facts.Description == "" || strings.Contains(p, strings.ToLower(facts.Description)),
		len(facts.Tech) == 0 || containsAny(p, facts.Tech),
		regexp.MustCompile(`(?i)three offers|3 offers|exactly 3`).MatchString(prompt),
		containsAll(p, `"name"`, `"angle"`, `"signal"`, `"proof"`, `"cta"`),
		hasSignalGuidance(p),
		regexp.MustCompile(`(?i)never invent|do not invent|grounded|real proof|proven`).MatchString(prompt),
		regexp.MustCompile(`(?i)distinct|unique|different|non-overlap`).MatchString(prompt),
		regexp.MustCompile(`(?i)industries|titles|exclude`).MatchString(prompt),
		strings.Contains(p, "product"),
	}
	return pct(checks)
}

func hasSignalGuidance(p string) bool {
	for _, code := range service.SignalCodes {
		if strings.Contains(p, strings.ToLower(code)) {
			return true
		}
	}
	return regexp.MustCompile(`(?i)signal (code|from|catalog|must|like)`).MatchString(p)
}

func evalOfferGuidance(ctx context.Context) float64 {
	prompt := captureSystemPrompt(ctx)
	p := strings.ToLower(prompt)
	checks := []bool{
		strings.Contains(p, "offer"),
		regexp.MustCompile(`(?i)distinct|unique|different|non-overlap|do not repeat`).MatchString(prompt),
		regexp.MustCompile(`(?i)signal.{0,40}(code|valid|catalog|offer|specific|match)`).MatchString(prompt),
		regexp.MustCompile(`(?i)proof.{0,40}(site|research|evidence|real|never invent|ground)`).MatchString(prompt),
		regexp.MustCompile(`(?i)\bcta\b|call to action|next step|clear ask`).MatchString(prompt),
		regexp.MustCompile(`(?i)(browse|search|research|data source|serp|enrich).{0,50}(offer|icp|sequence|before|first)`).MatchString(prompt),
	}
	return pct(checks)
}

func evalSequenceGuidance(ctx context.Context) float64 {
	prompt := captureSystemPrompt(ctx)
	p := strings.ToLower(prompt)
	checks := []bool{
		regexp.MustCompile(`(?i)three steps|3 steps|three-step|3-step`).MatchString(prompt),
		regexp.MustCompile(`(?i)one hook per (email|message)|single hook`).MatchString(prompt),
		regexp.MustCompile(`(?i)(under|max|below) ?1[0-9]{2} words|no links|no markdown|plain text`).MatchString(prompt),
		regexp.MustCompile(`(?i)\{\{first_name\}\}|merge tag|personaliz`).MatchString(prompt),
		regexp.MustCompile(`(?i)delay|day 0|day 3|follow.?up|polite close|sign.?off`).MatchString(prompt),
	}
	_ = p
	return pct(checks)
}

func captureSystemPrompt(ctx context.Context) string {
	st, svc := newService()
	defer st.Close()
	cap := &captureToolModel{}
	a := assistant.New(st, svc, cap, nil, nil, nil, discardLog())
	_, _ = a.Ask(ctx, "help me improve offers and sequences", "setup")
	return cap.system
}

// --------------------------------------------------------------- sequences

func evalSequenceQuality(ctx context.Context) (template, structure, content, modelPrompt, guidance float64) {
	var stSum, contentSum, promptSum float64
	var tSum float64
	for _, fx := range seqFixtures {
		steps := agent.FallbackSequence(agent.WriteInput{
			Company: fx.Company, Prospect: fx.Prospect, Offer: fx.Offer,
			Signal: fx.Signal, Product: fx.Product,
		})
		s, c := scoreSequence(fx, steps)
		stSum += s
		contentSum += c

		tSteps := agent.FallbackSequence(agent.WriteInput{
			Offer: fx.Offer, Signal: fx.Signal, Product: fx.Product,
		})
		tSum += scoreTemplateSequence(fx, tSteps)

		cap := &captureModel{response: stubSequenceJSON}
		writer := agent.NewWriter(cap)
		_, _ = writer.WriteSequence(ctx, agent.WriteInput{
			Company: fx.Company, Prospect: fx.Prospect, Offer: fx.Offer,
			Signal: fx.Signal, Product: fx.Product,
		})
		promptSum += scoreSequenceModelPrompt(cap.system, strings.Join(cap.users, "\n"), fx)
	}
	n := float64(len(seqFixtures))
	guidance = evalSequenceGuidance(ctx)
	return tSum / n, stSum / n, contentSum / n, promptSum / n, guidance
}

func scoreSequence(fx struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Signal   store.Observation
	Product  string
	ProdWord string
}, steps []store.TemplateStep) (structure, content float64) {
	sChecks := []bool{
		len(steps) == 3,
		len(steps) > 0 && allStepsFilled(steps),
		delaysCorrect(steps),
		labelsGood(steps),
		noMarkupOrLinks(steps),
	}
	structure = pct(sChecks)

	joinedBody := ""
	for _, s := range steps {
		joinedBody += " " + strings.ToLower(s.Body)
	}
	first := ""
	if len(steps) > 0 {
		first = strings.ToLower(steps[0].Subject + " " + steps[0].Body)
	}
	hook := fx.Signal.Value
	if hook == "" {
		hook = strings.ReplaceAll(fx.Signal.Code, "_", " ")
	}
	subjectGood := true
	for _, s := range steps {
		sub := strings.ToLower(strings.TrimSpace(s.Subject))
		if sub == "" || len(s.Subject) > 70 || strings.Contains(sub, "quick one") {
			subjectGood = false
		}
	}
	uniqueSubjects := map[string]bool{}
	for _, s := range steps {
		uniqueSubjects[strings.ToLower(strings.TrimSpace(s.Subject))] = true
	}
	if len(steps) > 0 && len(uniqueSubjects) != len(steps) {
		subjectGood = false
	}
	step2Unique := len(steps) > 1 &&
		!strings.Contains(strings.ToLower(steps[1].Body), strings.ToLower(fx.Offer.Proof)) &&
		len(strings.Fields(steps[1].Body)) >= 15
	softClose := len(steps) > 2 && len(strings.Fields(steps[2].Body)) <= 40 &&
		regexp.MustCompile(`(?i)leave|timing|door|thanks|no worries|close`).MatchString(steps[2].Body)

	cChecks := []bool{
		strings.Contains(first, strings.ToLower(hook)) || containsCodeWords(first, fx.Signal.Code),
		containsAny(joinedBody, []string{"{{first_name}}"}),
		strings.Contains(joinedBody, strings.ToLower(fx.ProdWord)),
		strings.Contains(joinedBody, strings.ToLower(fx.Company.Name)) || strings.Contains(joinedBody, strings.ToLower(fx.Company.Domain)),
		step2Unique,
		strings.Contains(first, strings.ToLower(fx.Offer.CTA)),
		subjectGood,
		maxBodyWords(steps) <= 120,
		strings.Contains(first, strings.ToLower(fx.Offer.Angle)),
		softClose,
	}
	content = pct(cChecks)
	return structure, content
}

func scoreTemplateSequence(fx struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Signal   store.Observation
	Product  string
	ProdWord string
}, steps []store.TemplateStep) float64 {
	joined := ""
	for _, s := range steps {
		joined += " " + strings.ToLower(s.Subject+" "+s.Body)
	}
	checks := []bool{
		len(steps) == 3,
		delaysCorrect(steps),
		strings.Contains(joined, "{{first_name}}"),
		!regexp.MustCompile(`(^|\s)there\s+—`).MatchString(joined),
		strings.Contains(joined, strings.ToLower(fx.ProdWord)),
	}
	return pct(checks)
}

func scoreSequenceModelPrompt(system, user string, fx struct {
	Company  store.Company
	Prospect store.Prospect
	Offer    store.Offer
	Signal   store.Observation
	Product  string
	ProdWord string
}) float64 {
	u := strings.ToLower(user)
	sys := strings.ToLower(system)
	all := u + " " + sys
	checks := []bool{
		strings.Contains(u, strings.ToLower(fx.Company.Name)),
		strings.Contains(u, strings.ToLower(fx.Company.Domain)),
		strings.Contains(u, fmt.Sprintf("%d employees", fx.Company.Size)) && strings.Contains(u, strings.ToLower(fx.Company.Geo)),
		strings.Contains(u, strings.ToLower(fx.Prospect.Name)) && strings.Contains(u, strings.ToLower(fx.Prospect.Title)),
		containsAll(u, strings.ToLower(fx.Offer.Name), strings.ToLower(fx.Offer.Angle), strings.ToLower(fx.Offer.Proof), strings.ToLower(fx.Offer.CTA)),
		strings.Contains(u, strings.ToLower(fx.Signal.Code)) && strings.Contains(u, strings.ToLower(fx.Signal.Value)),
		strings.Contains(u, strings.ToLower(fx.Product)),
		strings.Contains(u, strings.ToLower(fx.Signal.Evidence)),
		regexp.MustCompile(`(?i)one signal hook|one hook`).MatchString(system) && regexp.MustCompile(`(?i)never invent|only facts`).MatchString(system),
		regexp.MustCompile(`(?i)under 120 words|120 words`).MatchString(system) && regexp.MustCompile(`(?i)three steps|3 steps`).MatchString(system),
		strings.Contains(system, "{{first_name}}") && reAllIn(all, `json only`, `delay_hours`, `subject`, `body`),
	}
	return pct(checks)
}

// ------------------------------------------------------------- tool surface

func evalToolSurface(ctx context.Context) (adminPct, dataPct float64, violations int, health float64) {
	st, svc := newService()
	defer st.Close()
	a := assistant.New(st, svc, &llm.Mock{}, nil, nil, nil, discardLog())

	texts := make([]string, 0, len(a.Tools))
	healthChecks := []bool{}
	seen := map[string]bool{}
	for _, t := range a.Tools {
		text := strings.ToLower(t.Name + " " + t.Description)
		texts = append(texts, text)
		ok := t.Name != "" && t.Description != "" && len(t.Schema) > 0 && t.Run != nil && strings.Contains(string(t.Schema), "object")
		if seen[t.Name] {
			ok = false
		}
		seen[t.Name] = true
		healthChecks = append(healthChecks, ok)

		if forbiddenTool(t) {
			violations++
		}
		if forbiddenSchemaProps(t.Schema) {
			violations++
		}
	}

	adminPct = coverage(adminCapabilities, a.Tools)
	dataPct = coverage(dataSourceCapabilities, a.Tools)
	health = pct(healthChecks)
	_ = texts
	return adminPct, dataPct, violations, health
}

type capability struct {
	ID       string
	Pattern  *regexp.Regexp
	NameOnly bool
}

var adminCapabilities = []capability{
	{"get_state", regexp.MustCompile(`(?i)get_(state|status)`), true},
	{"update_icp", regexp.MustCompile(`(?i)(set|update|edit|replace)_icp`), true},
	{"update_product", regexp.MustCompile(`(?i)(set|update|edit)_product`), true},
	{"update_project", regexp.MustCompile(`(?i)(update|edit|rename)_project`), true},
	{"analyse_site", regexp.MustCompile(`(?i)(analys|audit|inspect|draft).{0,40}(site|url|homepage)|site.{0,20}(analys|facts|draft)|preview.{0,20}(offer|icp)`), false},
	{"complete_setup", regexp.MustCompile(`(?i)(complete|finish).{0,20}setup|setup.{0,20}(complete|finish)`), false},
	{"set_agent_prompt", regexp.MustCompile(`(?i)(agent|system).{0,20}prompt|prompt.{0,20}(update|edit|set)`), false},
	{"set_offers", regexp.MustCompile(`(?i)(set|update|edit)_offers?`), true},
	{"list_companies", regexp.MustCompile(`(?i)(list|read|get).{0,20}(compan|lead|prospect)`), false},
	{"delete_companies", regexp.MustCompile(`(?i)(delete|remove)_(compan|lead)`), true},
	{"discover_companies", regexp.MustCompile(`(?i)discover`), true},
	{"import_companies", regexp.MustCompile(`(?i)import.{0,30}(domain|compan|lead|list)`), false},
	{"enrich_company", regexp.MustCompile(`(?i)enrich.{0,20}(compan|lead|people|contact)|find.{0,20}(people|contacts)|people.{0,20}(search|find)`), false},
	{"list_sequences", regexp.MustCompile(`(?i)(list|read|get).{0,20}(sequence|template)`), false},
	{"create_sequence", regexp.MustCompile(`(?i)(create|new|add).*(sequence|template)`), true},
	{"update_sequence", regexp.MustCompile(`(?i)(update|edit|rewrite).*(sequence|template)`), true},
	{"delete_sequences", regexp.MustCompile(`(?i)(delete|remove).*(sequence|template)`), true},
	{"draft_sequence", regexp.MustCompile(`(?i)draft.{0,20}(sequence|email|steps)|write.{0,20}sequence`), false},
	{"enroll_companies", regexp.MustCompile(`(?i)enroll`), true},
	{"set_campaign_status", regexp.MustCompile(`(?i)(campaign|sequence).{0,30}(status|running|pause|resume|active|stop|start)|(pause|resume|start|stop).{0,20}(campaign|sequence)`), false},
	{"list_drafts", regexp.MustCompile(`(?i)(list|read|get).{0,20}(draft|outbox|approval)`), false},
	{"edit_draft", regexp.MustCompile(`(?i)(edit|update|rewrite).{0,20}(draft|outbox|email)`), false},
	{"approve_drafts", regexp.MustCompile(`(?i)approv`), true},
	{"reject_drafts", regexp.MustCompile(`(?i)(reject|decline|discard)`), true},
	{"list_conversations", regexp.MustCompile(`(?i)(list|read|get).{0,20}(conversation|repl|inbox|thread)`), false},
	{"snooze_conversation", regexp.MustCompile(`(?i)snooze|postpone`), false},
	{"suppress_contact", regexp.MustCompile(`(?i)suppress|do.?not.?contact|unsubscribe|opt.?out`), false},
	{"set_signal", regexp.MustCompile(`(?i)(set|update|confirm|toggle)_signal`), true},
	{"set_sending", regexp.MustCompile(`(?i)(set|update|edit)_sending`), true},
	{"pause_resume", regexp.MustCompile(`(?i)(pause|resume|kill.?switch)`), false},
	{"add_mailbox", regexp.MustCompile(`(?i)(add|open|connect|create).{0,20}mailbox|mailbox.{0,20}form`), false},
	{"test_mailbox", regexp.MustCompile(`(?i)(test|verify|check).{0,20}mailbox|mailbox.{0,20}(test|verify)`), false},
	{"list_mailboxes", regexp.MustCompile(`(?i)(list|read|get).{0,20}mailbox`), false},
	{"list_projects", regexp.MustCompile(`(?i)^(list|get)_projects?$`), true},
	{"switch_project", regexp.MustCompile(`(?i)(activate|switch|select).{0,20}project`), false},
	{"create_backup", regexp.MustCompile(`(?i)backup`), false},
	{"export_data", regexp.MustCompile(`(?i)(export|csv|download).{0,20}(data|leads|contacts|companies|outbox)`), false},
	{"import_backup", regexp.MustCompile(`(?i)(import|restore).{0,20}backup|backup.{0,20}(import|restore)`), false},
}

var dataSourceCapabilities = []capability{
	{"browse_site", regexp.MustCompile(`(?i)browse|render.{0,20}(url|page|site)|fetch.{0,20}(page|site|url)`), false},
	{"web_search", regexp.MustCompile(`(?i)(search|query).{0,20}(web|serp|google|internet)|serper`), false},
	{"serp_organic", regexp.MustCompile(`(?i)(serp|organic).{0,20}rank|rank.{0,20}(serp|organic)|serp_rank`), false},
	{"ranked_keywords", regexp.MustCompile(`(?i)ranked.?keyword|keyword.{0,15}(volume|difficulty)|keywords.{0,15}(domain|site)`), false},
	{"enrich_people", regexp.MustCompile(`(?i)enrich|find.{0,20}(people|contacts?)|people.{0,20}(search|find)|contacts?.{0,20}(search|find)`), false},
	{"verify_email", regexp.MustCompile(`(?i)(verify|validat).{0,20}email|email.{0,20}(verify|validat|status)`), false},
	{"site_analysis", regexp.MustCompile(`(?i)(analys|extract|profile|derive).{0,20}(site|homepage|html|facts)`), false},
	{"discovery_search", regexp.MustCompile(`(?i)discover`), true},
}

func coverage(defs []capability, tools []assistant.Tool) float64 {
	hit := make([]bool, len(defs))
	for _, t := range tools {
		text := strings.ToLower(t.Name + " " + t.Description)
		for i, d := range defs {
			if hit[i] {
				continue
			}
			target := text
			if d.NameOnly {
				target = strings.ToLower(t.Name)
			}
			if d.Pattern.MatchString(target) {
				hit[i] = true
			}
		}
	}
	return pct(hit)
}

var forbiddenName = regexp.MustCompile(`(?i)(delete_project|create_project|new_project|sql|database|query_db|raw_db|dump_db|secret|api_key|apikey|password|credential|refresh_token|access_token|set_model|list_models|switch_model|change_model|set_integration|integration|provider_key|send_email|send_mail|^send$)`)

func forbiddenTool(t assistant.Tool) bool {
	return forbiddenName.MatchString(strings.TrimSpace(t.Name))
}

func forbiddenSchemaProps(raw json.RawMessage) bool {
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return false
	}
	bad := map[string]bool{
		"password": true, "passwd": true, "api_key": true, "apikey": true,
		"secret": true, "token": true, "refresh_token": true, "client_secret": true,
		"credentials": true, "sql": true, "raw_sql": true, "database": true,
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if bad[strings.ToLower(k)] {
					return true
				}
				if walk(val) {
					return true
				}
			}
		case []any:
			for _, val := range x {
				if walk(val) {
					return true
				}
			}
		}
		return false
	}
	return walk(schema)
}

// ------------------------------------------------------------------ helpers

const stubDraftJSON = `{"icp":{"industries":["SaaS"],"size":"10-200","titles":["CTO"],"geo":["US"],"triggers":["TECH_STACK"],"exclude":["agencies"]},"offers":[{"name":"Ship faster","angle":"Unblock the roadmap.","signal":"HIRING_ROLE — role open","proof":"Two builds shipped.","cta":"30-minute call"},{"name":"Rescue AI apps","angle":"Fix a fragile prototype.","signal":"AI_BUILT_APP — Lovable","proof":"Five risks ranked.","cta":"Book the review"},{"name":"Harden frontend","angle":"Make the product reliable.","signal":"NO_SCHEMA_MARKUP — missing schema","proof":"Faster release cadence.","cta":"30-minute call"}],"product_text":"senior engineering capacity"}`

const stubSequenceJSON = `[{"delay_hours":0,"subject":"one","body":"Hi {{first_name}}"},{"delay_hours":72,"subject":"two","body":"Follow-up."},{"delay_hours":168,"subject":"three","body":"Closing note."}]`

type captureModel struct {
	system, user string
	users        []string
	response     string
}

func (c *captureModel) Complete(_ context.Context, system, user string) (string, error) {
	c.system = system
	c.user = user
	c.users = append(c.users, user)
	return c.response, nil
}
func (c *captureModel) Name() string { return "capture" }

type captureToolModel struct {
	system string
}

func (c *captureToolModel) Complete(context.Context, string, string) (string, error) {
	return "ok", nil
}
func (c *captureToolModel) Name() string { return "capture-tools" }
func (c *captureToolModel) CompleteTools(_ context.Context, system string, _ []llm.Message, _ []llm.Tool) (llm.Turn, error) {
	c.system = system
	return llm.Turn{Text: "guidance captured"}, nil
}

type staticRenderer struct{ html string }

func (s staticRenderer) Render(_ context.Context, raw string, _ browser.Options) (browser.Page, error) {
	return browser.Page{URL: raw, HTML: s.html, Title: ""}, nil
}
func (s staticRenderer) Available() bool { return true }
func (s staticRenderer) Name() string    { return "bench" }

var tempDirs []string

func cleanupTemps() {
	for _, d := range tempDirs {
		_ = os.RemoveAll(d)
	}
}

func newService() (*store.Store, *service.Service) {
	dir, err := os.MkdirTemp("", "barney-bench-*")
	if err != nil {
		panic(err)
	}
	tempDirs = append(tempDirs, dir)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 31)
	}
	st, err := store.Open(context.Background(), filepath.Join(dir, "bench.db"), key, discardLog())
	if err != nil {
		panic(err)
	}
	svc := service.New(st, nil, discardLog())
	return st, svc
}

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func pct(checks []bool) float64 {
	if len(checks) == 0 {
		return 0
	}
	passed := 0
	for _, ok := range checks {
		if ok {
			passed++
		}
	}
	return float64(passed) / float64(len(checks)) * 100
}

func containsAll(haystack string, needles ...string) bool {
	for _, n := range needles {
		if !strings.Contains(haystack, strings.ToLower(n)) {
			return false
		}
	}
	return true
}

func containsAny(haystack string, needles []string) bool {
	lower := strings.ToLower(haystack)
	for _, n := range needles {
		if strings.Contains(lower, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func containsCodeWords(text, code string) bool {
	for _, w := range strings.Split(strings.ToLower(code), "_") {
		if len(w) >= 4 && strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func allStepsFilled(steps []store.TemplateStep) bool {
	for _, s := range steps {
		if strings.TrimSpace(s.Subject) == "" || strings.TrimSpace(s.Body) == "" {
			return false
		}
	}
	return true
}

func delaysCorrect(steps []store.TemplateStep) bool {
	if len(steps) != 3 {
		return false
	}
	return steps[0].DelayHours == 0 && steps[1].DelayHours == 72 && steps[2].DelayHours == 168
}

func labelsGood(steps []store.TemplateStep) bool {
	for _, s := range steps {
		if !strings.HasPrefix(strings.TrimSpace(s.Delay), "Day") {
			return false
		}
	}
	return len(steps) > 0
}

func noMarkupOrLinks(steps []store.TemplateStep) bool {
	for _, s := range steps {
		text := strings.ToLower(s.Subject + " " + s.Body)
		for _, bad := range []string{"http://", "https://", "**", "```", "[link]"} {
			if strings.Contains(text, bad) {
				return false
			}
		}
	}
	return true
}

func maxBodyWords(steps []store.TemplateStep) int {
	max := 0
	for _, s := range steps {
		if n := len(strings.Fields(s.Body)); n > max {
			max = n
		}
	}
	return max
}

func reAllIn(text string, needles ...string) bool {
	lower := strings.ToLower(text)
	for _, n := range needles {
		if !strings.Contains(lower, n) {
			return false
		}
	}
	return true
}

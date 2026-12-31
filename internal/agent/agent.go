// Package agent is the outreach heartbeat: one eino graph, one action per run.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/cloudwego/eino/compose"

	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/dataforseo"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
)

// Actions the graph can pick.
const (
	ActionDiscover = "discover"
	ActionProfile  = "profile"
	ActionEnrich   = "enrich"
	ActionWrite    = "write"
	ActionSend     = "send"
	ActionPoll     = "poll"
	ActionIdle     = "idle"
)

// SearchResult is one organic result from Serper.
type SearchResult struct {
	Title   string
	Link    string
	Snippet string
}

// RankSource is the paid SERP/keyword provider (DataForSEO).
type RankSource interface {
	Available() bool
	OrganicSERP(ctx context.Context, keyword, location, language string) ([]dataforseo.SerpResult, error)
	RankedKeywords(ctx context.Context, domain string, limit int) ([]dataforseo.RankedKeyword, error)
}

// Searcher is the discovery provider.
type Searcher interface {
	Search(ctx context.Context, query string) ([]SearchResult, error)
}

// PeopleFinder is the Enrich surface the agent uses.
type PeopleFinder interface {
	DomainSearch(ctx context.Context, domains []string, limitPerDomain int) ([]enrich.Person, error)
	DomainSearchNoEmail(ctx context.Context, domains []string, limitPerDomain int) ([]enrich.Person, error)
	SearchLeads(ctx context.Context, q enrich.LeadSearchQuery) ([]enrich.LeadFinderLead, bool, error)
	RevealEmails(ctx context.Context, leadIDs []string) (map[string]string, error)
	FindEmail(ctx context.Context, firstName, lastName, domainName string) (string, bool, error)
	Validate(ctx context.Context, email string) (enrich.Validation, error)
	ReverseLookup(ctx context.Context, email string) (enrich.Person, error)
	Balance(ctx context.Context) (float64, error)
}

// Writer drafts sequences and replies.
type Writer interface {
	WriteSequence(ctx context.Context, in WriteInput) ([]store.TemplateStep, error)
	WriteReply(ctx context.Context, in ReplyInput) (string, error)
}

// Sender delivers one approved email.
type Sender interface {
	Send(ctx context.Context, m store.Mailbox, msg mail.Message) (string, error)
}

// Poller reads inbound mail for a mailbox.
type Poller interface {
	Poll(ctx context.Context, m store.Mailbox, since time.Time) ([]mail.Received, error)
}

// State is the graph's shared value.
type State struct {
	Action string
	Reason string
	Result string

	Paused     bool
	Quiet      bool
	ICPReady   bool
	Enrichable bool
	Discover   bool

	Due       int
	PollDue   bool
	ToWrite   int
	ToEnrich  int
	ToProfile int
	Sent      int
	Replies   int

	// JobID is the claimed manual discovery job for this run, or "" when
	// discovery is running on the automatic path with no queued job.
	JobID string

	MaxPerRun int
}

// Agent wires the graph to real or fake clients.
type Agent struct {
	Store   *store.Store
	Search  Searcher
	People  PeopleFinder
	Writer  Writer
	Mail    Sender
	Poller  Poller
	Browser browser.Renderer
	Ranks   RankSource
	HTTP    *http.Client
	Log     *slog.Logger
	Now     func() time.Time

	MaxCredits int // per run, from sending.max_credits
	runnable   compose.Runnable[*State, *State]
}

// New compiles the graph once. Missing providers are allowed: the matching
// action then records why it cannot run.
func New(st *store.Store, search Searcher, people PeopleFinder, writer Writer, sender Sender, poller Poller, renderer browser.Renderer, ranks RankSource, log *slog.Logger) (*Agent, error) {
	if log == nil {
		log = slog.Default()
	}
	a := &Agent{
		Store:      st,
		Search:     search,
		People:     people,
		Writer:     writer,
		Mail:       sender,
		Poller:     poller,
		Browser:    renderer,
		Ranks:      ranks,
		HTTP:       SafeClient(),
		Log:        log,
		Now:        func() time.Time { return time.Now().UTC() },
		MaxCredits: 100,
	}
	runnable, err := a.buildGraph(context.Background())
	if err != nil {
		return nil, err
	}
	a.runnable = runnable
	return a, nil
}

// Run executes exactly one action against the agent's current store. Expired
// job leases are reclaimed at claim time (store.ClaimJob), so no separate
// requeue step is needed here.
func (a *Agent) Run(ctx context.Context) (*State, error) {
	if a == nil || a.runnable == nil {
		return nil, errors.New("agent: not initialised")
	}
	state, err := a.runnable.Invoke(ctx, &State{})
	if err == nil && state != nil && state.Action != "" && state.Action != ActionIdle {
		_ = a.Store.SetSetting(ctx, "last_action", state.Action)
	}
	return state, err
}

// RunWith executes one action against another project's store. The worker
// serialises runs, so swapping the field is safe and lets one compiled graph
// serve every project.
func (a *Agent) RunWith(ctx context.Context, st *store.Store) (*State, error) {
	if a == nil || a.runnable == nil {
		return nil, errors.New("agent: not initialised")
	}
	previous := a.Store
	a.Store = st
	defer func() { a.Store = previous }()
	return a.Run(ctx)
}

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Agent) logEvent(ctx context.Context, kind, text string, needs bool) {
	a.Store.AddEvent(ctx, kind, text, needs)
}

// searcherAvailable reports whether a search provider is configured. A nil
// searcher and a hot-swappable holder with no client inside both count as
// not configured, so "no provider" stays deferrable (queued work waits)
// rather than becoming a failing provider.
func searcherAvailable(s Searcher) bool {
	if s == nil {
		return false
	}
	if a, ok := s.(interface{ Available() bool }); ok {
		return a.Available()
	}
	return true
}

// peopleAvailable is searcherAvailable for the enrichment provider.
func peopleAvailable(p PeopleFinder) bool {
	if p == nil {
		return false
	}
	if a, ok := p.(interface{ Available() bool }); ok {
		return a.Available()
	}
	return true
}

// buildGraph assembles START → load → decide → {action} → END.
func (a *Agent) buildGraph(ctx context.Context) (compose.Runnable[*State, *State], error) {
	g := compose.NewGraph[*State, *State]()

	nodes := map[string]func(context.Context, *State) (*State, error){
		"load":         a.load,
		"decide":       a.decide,
		ActionDiscover: a.discover,
		ActionProfile:  a.profile,
		ActionEnrich:   a.enrich,
		ActionWrite:    a.write,
		ActionSend:     a.send,
		ActionPoll:     a.poll,
		ActionIdle:     a.idle,
	}
	for name, fn := range nodes {
		fn := fn
		if err := g.AddLambdaNode(name, compose.InvokableLambda(func(ctx context.Context, s *State) (*State, error) {
			return fn(ctx, s)
		})); err != nil {
			return nil, err
		}
	}
	if err := g.AddEdge(compose.START, "load"); err != nil {
		return nil, err
	}
	if err := g.AddEdge("load", "decide"); err != nil {
		return nil, err
	}
	branch := compose.NewGraphBranch(func(ctx context.Context, s *State) (string, error) {
		return s.Action, nil
	}, map[string]bool{
		ActionDiscover: true, ActionProfile: true, ActionEnrich: true,
		ActionWrite: true, ActionSend: true, ActionPoll: true, ActionIdle: true,
	})
	if err := g.AddBranch("decide", branch); err != nil {
		return nil, err
	}
	for _, action := range []string{ActionDiscover, ActionProfile, ActionEnrich, ActionWrite, ActionSend, ActionPoll, ActionIdle} {
		if err := g.AddEdge(action, compose.END); err != nil {
			return nil, err
		}
	}
	return g.Compile(ctx, compose.WithGraphName("barney-outreach"))
}

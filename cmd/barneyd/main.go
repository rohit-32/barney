package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/api"
	"github.com/oc-products/barney/internal/assistant"
	"github.com/oc-products/barney/internal/auth"
	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/config"
	"github.com/oc-products/barney/internal/dataforseo"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/logs"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func env(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// modelClient prefers an explicit provider, then whichever key is present in
// the environment or the encrypted store. No key means nil, and the writer
// uses its deterministic fallback. A saved dashboard choice wins over both.
func modelClient(ctx context.Context, st *store.Store) llm.Client {
	get := func(name string) string { return st.EnvOrSecret(ctx, name) }
	// Dev-only: BARNEY_MOCK_MODEL=1 gives the assistant a scripted model so the
	// tool loop can be exercised without a paid key. It never reaches a
	// provider and says so in the reply.
	if env("BARNEY_MOCK_MODEL") == "1" {
		return &llm.Mock{Turns: []llm.Turn{
			{Calls: []llm.ToolCall{{ID: "1", Name: "get_state", Input: json.RawMessage(`{}`)}}},
			{Text: "Mock model: tools are wired. Add a real Anthropic or OpenAI key in Settings for actual answers."},
		}}
	}
	// The dashboard's saved provider + model is authoritative; otherwise the
	// environment decides, then key presence.
	provider, model := strings.ToLower(env("LLM_PROVIDER")), env("LLM_MODEL")
	var saved struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := st.GetSetting(ctx, "llm_model", &saved); err == nil && saved.Provider != "" {
		provider, model = saved.Provider, saved.Model
	}
	return llm.Resolve(get, provider, model)
}

func heartbeat() time.Duration {
	minutes := 15
	if raw := env("HEARTBEAT_MINUTES"); raw != "" {
		if parsed, err := time.ParseDuration(raw + "m"); err == nil && parsed > 0 {
			minutes = int(parsed.Minutes())
		}
	}
	return time.Duration(minutes) * time.Minute
}

func logRetention() (time.Duration, int) {
	days, rows := 14, 200000
	if raw := env("BARNEY_LOG_RETENTION_DAYS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			days = parsed
		}
	}
	if raw := env("BARNEY_LOG_MAX_ROWS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			rows = parsed
		}
	}
	return time.Duration(days) * 24 * time.Hour, rows
}

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("barneyd %s (%s, %s)\n", version, commit, date)
		return
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		log.Error("bootstrap", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logStore, logsErr := logs.Open(filepath.Join(filepath.Dir(cfg.DBPath), "logs.db"))
	if logsErr != nil {
		log.Warn("admin log store unavailable; logging to stdout only", "error", logsErr)
	} else {
		defer logStore.Close()
		log = slog.New(logs.NewHandler(logStore, slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
		retention, maxRows := logRetention()
		logStore.StartPrune(ctx, retention, maxRows)
	}

	// Binding beyond loopback exposes the (authenticated) API beyond this
	// machine. That is the intended deployment behind a TLS-terminating
	// reverse proxy, but it must be said out loud.
	if host, _, err := net.SplitHostPort(cfg.BindAddr); err == nil {
		switch host {
		case "127.0.0.1", "localhost", "::1":
		default:
			log.Warn("listening beyond loopback — terminate TLS at a reverse proxy and forward X-Forwarded-Proto so the refresh cookie is Secure", "addr", cfg.BindAddr)
		}
	}

	key, err := cfg.MasterKey()
	if err != nil {
		log.Error("master key", "error", err)
		os.Exit(1)
	}
	st, err := store.Open(ctx, cfg.DBPath, key, log)
	if err != nil {
		log.Error("open database", "error", err)
		os.Exit(1)
	}
	defer st.Close()
	if logStore != nil {
		st.Logs = logStore
	}

	model := llm.NewSwitch(modelClient(ctx, st))
	// Provider clients are hot-swappable (same pattern as llm.Switch): keys
	// saved or deleted in Settings take effect without a restart, so the
	// agent, assistant and API share these holders instead of boot-time
	// clients. A key in the environment still wins over the stored one.
	serperSwitch := agent.NewSearchSwitch(agent.NewSerper(st.EnvOrSecret(ctx, "SERPER_API_KEY")))
	enrichSwitch := enrich.NewSwitch(buildEnrichClient(ctx, st))
	ranksSwitch := dataforseo.NewSwitch(buildRanksClient(ctx, st))
	renderer := browser.New(browser.ConfigFromEnv(), agent.SafeClient())
	svc := service.New(st, model, log)
	mailSvc := mail.NewService(st, log)
	ag, err := agent.New(
		st,
		serperSwitch,
		enrichSwitch,
		agent.NewWriter(model),
		mailSvc,
		mailSvc,
		renderer,
		ranksSwitch,
		log,
	)
	if err != nil {
		log.Error("agent", "error", err)
		os.Exit(1)
	}

	// One run at a time: the heartbeat and the dashboard's manual triggers
	// share the same graph and SQLite writer.
	var runMu sync.Mutex
	run := func() {
		runMu.Lock()
		defer runMu.Unlock()
		projects, err := st.ListProjects(ctx)
		if err != nil || len(projects) == 0 {
			log.Warn("agent run: no projects", "error", err)
			return
		}
		for _, project := range projects {
			projectStore, err := st.ProjectStore(ctx, project.ID)
			if err != nil {
				log.Warn("agent project open", "source", "worker", "event", "worker.project_open", "project_id", project.ID, "project", project.Name, "error", err)
				continue
			}
			started := time.Now()
			state, err := ag.RunWith(ctx, projectStore)
			_ = projectStore.Close()
			if err != nil {
				log.Warn("agent run", "source", "worker", "event", "worker.run", "project_id", project.ID, "project", project.Name, "error", err, "duration_ms", time.Since(started).Milliseconds())
				continue
			}
			if state != nil && !state.Paused {
				log.Info("agent run", "source", "worker", "event", "worker.run", "project_id", project.ID, "project", project.Name, "action", state.Action, "reason", state.Reason, "result", state.Result, "duration_ms", time.Since(started).Milliseconds())
			}
		}
	}
	trigger := func() { go run() }

	if cfg.Mode == "worker" || cfg.Mode == "all" {
		go func() {
			ticker := time.NewTicker(heartbeat())
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					run()
				}
			}
		}()
	}

	if cfg.Mode == "worker" {
		log.Info("worker running", "heartbeat", heartbeat())
		<-ctx.Done()
		return
	}

	chat := assistant.New(st, svc, model, renderer, serperAdapter{client: serperSwitch}, ranksSwitch, log)
	chat.People = enrichSwitch
	chat.Enricher = ag
	chat.Mail = mailSvc
	authMgr := auth.New(cfg.AdminUser, cfg.AdminPass, cfg.JWTSecret, st)
	srv, handler := api.New(log, st, svc, ag, mailSvc, model, enrichSwitch, authMgr, trigger)
	// Saving/deleting a provider key in Settings rebuilds these clients in
	// place (env still wins). No restart needed.
	handler.RefreshProviders = func(ctx context.Context) {
		serperSwitch.Set(agent.NewSerper(st.EnvOrSecret(ctx, "SERPER_API_KEY")))
		enrichSwitch.Set(buildEnrichClient(ctx, st))
		ranksSwitch.Set(buildRanksClient(ctx, st))
		model.Set(modelClient(ctx, st))
		handler.ModelName = model.Name()
	}
	handler.BrowserName = renderer.Name()
	if model != nil {
		handler.ModelName = model.Name()
	}
	handler.Assistant = chat
	handler.Model = model
	if name := model.Name(); name != "" {
		log.Info("model ready", "model", name)
	} else {
		log.Warn("no model configured: writer and assistant use the deterministic fallback; add a key in Settings")
	}
	log.Info("providers ready", "serper", serperSwitch.Available(), "enrich", enrichSwitch.Available(), "dataforseo", ranksSwitch.Available())
	log.Info("api listening", "addr", cfg.BindAddr)
	if err := (echo.StartConfig{Address: cfg.BindAddr, HideBanner: true}).Start(ctx, srv); err != nil {
		log.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

// buildEnrichClient builds the Enrich client for the currently configured
// key (env wins over store), or nil when no key is configured.
func buildEnrichClient(ctx context.Context, st *store.Store) *enrich.Client {
	if key := st.EnvOrSecret(ctx, "ENRICH_API_KEY"); key != "" {
		_, _, _, sending, _, _ := st.Settings(ctx)
		maxCredits := sending.MaxCredits
		if maxCredits <= 0 {
			maxCredits = 100
		}
		return enrich.New(env("ENRICH_BASE_URL"), key, maxCredits)
	}
	return nil
}

// buildRanksClient builds the DataForSEO client for the currently configured
// credentials, or nil when either half is missing.
func buildRanksClient(ctx context.Context, st *store.Store) *dataforseo.Client {
	return dataforseo.New(st.EnvOrSecret(ctx, "DATAFORSEO_LOGIN"), st.EnvOrSecret(ctx, "DATAFORSEO_PASSWORD"), 1.0)
}

// serperAdapter adapts agent.Searcher to the assistant's string result shape.
// It wraps the shared SearchSwitch, so it tracks key changes live.
type serperAdapter struct {
	client agent.Searcher
}

// Available reports whether the wrapped searcher has a client installed.
func (s serperAdapter) Available() bool {
	if s.client == nil {
		return false
	}
	if av, ok := s.client.(interface{ Available() bool }); ok {
		return av.Available()
	}
	return true
}

func (s serperAdapter) Search(ctx context.Context, query string) ([]string, error) {
	results, err := s.client.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(results))
	for _, r := range results {
		out = append(out, r.Title+" — "+r.Link)
	}
	return out, nil
}

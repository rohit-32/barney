package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/api"
	"github.com/oc-products/barney/internal/config"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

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

	switch cfg.Mode {
	case "worker":
		log.Info("worker mode is not implemented yet")
		<-ctx.Done()
	default:
		// The database-backed engine arrives in phase 1; the surface still
		// boots so the UI and tracker are reviewable.
		srv := api.New(log)
		log.Info("api listening", "addr", cfg.BindAddr)
		if err := (echo.StartConfig{Address: cfg.BindAddr, HideBanner: true}).Start(ctx, srv); err != nil {
			log.Error("api stopped", "error", err)
			os.Exit(1)
		}
	}
}

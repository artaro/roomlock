// Command api runs the Roomlock HTTP API.
package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/artaro/roomlock/api/internal/config"
	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/httpapi"
	"github.com/artaro/roomlock/api/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Wait up to 20 s for the database: less than the liveness probe's 30 s,
	// so a slow Postgres after a reboot doesn't get this pod killed.
	connectCtx, cancelConnect := context.WithTimeout(ctx, 20*time.Second)
	pool, err := db.Connect(connectCtx, cfg.DatabaseURL)
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	ln, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return err
	}
	handler := httpapi.NewRouter(httpapi.Deps{
		Logger: logger,
		DB:     pool,
		Hotels: hotel.NewRepository(pool),
	})
	return server.Serve(ctx, ln, handler, cfg.ShutdownTimeout, logger)
}

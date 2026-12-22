// Command ha-linky-go synchronizes the data of Linky smart meters with the
// energy dashboard of Home Assistant. It is a port of ha-linky.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"
	_ "time/tzdata"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv)
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string) error {
	flags := flag.NewFlagSet("ha-linky-go", flag.ContinueOnError)
	once := flags.Bool("once", false, "synchronize once and exit, to run from cron or a systemd timer")
	optionsPath := flags.String("options", "/data/options.json", "configuration `file`")
	csvDir := flags.String("csv-dir", "/config", "`folder` of the CSV history files")
	if err := flags.Parse(args); err != nil {
		return err
	}

	logger, err := newLogger(os.Stderr, getenv("LOG_LEVEL"))
	if err != nil {
		return err
	}
	slog.SetDefault(logger)
	slog.Info("ha-linky-go is starting", "version", version)
	if tz := getenv("TZ"); tz != "" {
		location, err := time.LoadLocation(tz)
		if err != nil {
			return fmt.Errorf("invalid TZ: %w", err)
		}
		time.Local = location
	}
	meters, err := loadConfig(*optionsPath)
	if err != nil {
		return err
	}
	if len(meters) == 0 {
		slog.Warn("no meter with a PRM and a token", "file", *optionsPath)
		return nil
	}

	app := &App{
		meters:   meters,
		haURL:    getenv("WS_URL"),
		haToken:  getenv("SUPERVISOR_TOKEN"),
		consoURL: getenv("CONSO_API_URL"),
		csvDir:   *csvDir,
		now:      time.Now,
	}
	if app.haURL == "" {
		return errors.New("WS_URL is required, e.g. ws://192.168.1.10:8123/api/websocket")
	}
	if app.haToken == "" {
		return errors.New("SUPERVISOR_TOKEN is required: create a long-lived access token in your Home Assistant profile")
	}
	if app.consoURL == "" {
		app.consoURL = consoAPI
	}

	if err := app.resetAll(ctx); err != nil {
		return err
	}
	if !app.hasMeterToSync() {
		slog.Info("no meter to sync")
		return nil
	}
	if err := app.syncAll(ctx); err != nil {
		return err
	}
	if *once {
		return nil
	}

	// A random time, to spread the load on the API.
	offset := rand.N(90 * time.Minute)
	for {
		debug.FreeOSMemory() // nothing to do for hours, give the memory back
		next := nextSync(time.Now(), offset)
		slog.Info("next sync planned", "at", next)
		if !sleepUntil(ctx, next) {
			slog.Info("stopped")
			return nil
		}
		if err := app.syncAll(ctx); err != nil {
			slog.Error("sync failed", "error", err)
		}
	}
}

// sleepUntil waits for a wall clock time, and returns false if ctx is done
// before. It checks the clock regularly because timers do not advance while
// the computer is suspended.
func sleepUntil(ctx context.Context, t time.Time) bool {
	for {
		remaining := time.Until(t)
		if remaining <= 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(min(remaining, 10*time.Minute)):
		}
	}
}

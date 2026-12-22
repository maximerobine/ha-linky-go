package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestLogLevel(t *testing.T) {
	tests := map[string]struct{ debug, info bool }{
		"": {false, true}, "info": {false, true}, "debug": {true, true}, "WARN": {false, false},
	}
	for level, want := range tests {
		logger, err := newLogger(&bytes.Buffer{}, level)
		if err != nil {
			t.Errorf("%q: %v", level, err)
			continue
		}
		ctx := context.Background()
		if d, i := logger.Enabled(ctx, slog.LevelDebug), logger.Enabled(ctx, slog.LevelInfo); d != want.debug || i != want.info {
			t.Errorf("%q: debug %v, info %v, want %+v", level, d, i, want)
		}
	}
	if _, err := newLogger(&bytes.Buffer{}, "verbose"); err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Errorf("got error %v, want one about LOG_LEVEL", err)
	}
}

// Logs end up in public issues, and a PRM identifies a home.
func TestLogsHidePRMs(t *testing.T) {
	const prm = "12345678901234"
	var out bytes.Buffer
	logger, err := newLogger(&out, "debug")
	if err != nil {
		t.Fatal(err)
	}
	_, httpErr := http.Get("http://127.0.0.1:1/api?pointId=" + prm)
	if httpErr == nil || !strings.Contains(httpErr.Error(), prm) {
		t.Fatalf("expected an error with the URL, got %v", httpErr)
	}

	logger.With("prm", prm).Info("message about "+prm,
		"id", "linky:"+prm+"_cost", "file", "/config/historique_conso_"+prm+"_2024.csv",
		"error", errors.Join(httpErr, errors.New("PRM "+prm)))

	if s := out.String(); strings.Contains(s, prm) || strings.Count(s, "…1234") != 6 {
		t.Errorf("want 6 shortened PRMs and no full one, got %s", s)
	}
}

func TestRunRejectsUnknownLogLevel(t *testing.T) {
	err := runWith(t, context.Background(), oneMeter, map[string]string{"LOG_LEVEL": "verbose"}, "-once")
	if err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Errorf("got error %v, want one about LOG_LEVEL", err)
	}
}

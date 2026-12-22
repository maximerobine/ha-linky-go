package main

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"time"
)

// newLogger returns a text logger for the given level, "info" by default. It
// only shows the end of the PRMs, wherever they are, because logs get shared
// and a PRM identifies a home.
func newLogger(w io.Writer, level string) (*slog.Logger, error) {
	minLevel := slog.LevelInfo
	if level != "" {
		if err := minLevel.UnmarshalText([]byte(level)); err != nil {
			return nil, fmt.Errorf("invalid LOG_LEVEL %q, expected debug, info, warn or error", level)
		}
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: minLevel, ReplaceAttr: formatAttr})), nil
}

var fullPRM = regexp.MustCompile(`\d{10}(\d{4})`)

func formatAttr(_ []string, a slog.Attr) slog.Attr {
	switch value := a.Value.Any().(type) {
	case time.Time:
		a.Value = slog.StringValue(value.Format(time.RFC3339))
	case string:
		a.Value = slog.StringValue(fullPRM.ReplaceAllString(value, "…$1"))
	case error:
		a.Value = slog.StringValue(fullPRM.ReplaceAllString(value.Error(), "…$1"))
	}
	return a
}

func (m MeterConfig) log() *slog.Logger { return slog.With("prm", m.PRM, "kind", m.kind()) }

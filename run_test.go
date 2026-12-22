package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runWith(t *testing.T, ctx context.Context, options string, env map[string]string, args ...string) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "options.json")
	if err := os.WriteFile(path, []byte(options), 0o600); err != nil {
		t.Fatal(err)
	}
	args = append(args, "-options", path, "-csv-dir", t.TempDir())
	return run(ctx, args, func(name string) string { return env[name] })
}

const oneMeter = `{"meters": [{"prm": "11111111111111", "token": "TOKEN"}]}`

func TestRunOnceSyncsAndReturns(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	env := map[string]string{"WS_URL": ha.wsURL(), "SUPERVISOR_TOKEN": haToken, "CONSO_API_URL": api.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runWith(t, ctx, strings.Replace(oneMeter, "TOKEN", testToken, 1), env, "-once"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Error("-once must not wait for the next synchronization")
	}
	if len(ha.stats["linky:"+testPRM]) != 2 {
		t.Errorf("statistics were not imported: %v", ha.stats)
	}
}

func TestRunWaitsUntilStopped(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	env := map[string]string{"WS_URL": ha.wsURL(), "SUPERVISOR_TOKEN": haToken, "CONSO_API_URL": api.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := runWith(t, ctx, strings.Replace(oneMeter, "TOKEN", testToken, 1), env); err != nil {
		t.Errorf("a requested stop is not an error, got %v", err)
	}
	if ctx.Err() == nil {
		t.Error("run returned before being stopped")
	}
}

func TestRunStopsAfterResetWhenThereIsNothingToSync(t *testing.T) {
	ha := newFakeHA(t)
	ha.stats["linky:1"] = []Statistic{{"2023-10-01T00:00:00+02:00", 1, 1}}
	env := map[string]string{"WS_URL": ha.wsURL(), "SUPERVISOR_TOKEN": haToken}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runWith(t, ctx, `{"meters": [{"prm": "1", "token": "t", "action": "reset"}]}`, env); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil || len(ha.stats) != 0 {
		t.Errorf("want an immediate stop without statistics, got %v, %v", ctx.Err(), ha.stats)
	}
}

func TestRunReportsMissingSettings(t *testing.T) {
	valid := map[string]string{"WS_URL": "ws://localhost:1", "SUPERVISOR_TOKEN": "x"}
	for missing := range valid {
		env := map[string]string{}
		for name, value := range valid {
			if name != missing {
				env[name] = value
			}
		}
		if err := runWith(t, context.Background(), oneMeter, env, "-once"); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: got error %v", missing, err)
		}
	}
}

// Go silently uses UTC when TZ is unknown, which would shift all the data.
func TestRunRejectsUnknownTimezone(t *testing.T) {
	env := map[string]string{"WS_URL": "ws://localhost:1", "SUPERVISOR_TOKEN": "x", "TZ": "Europe/Pari"}
	if err := runWith(t, context.Background(), oneMeter, env, "-once"); err == nil || !strings.Contains(err.Error(), "TZ") {
		t.Errorf("got error %v, want one about TZ", err)
	}
}

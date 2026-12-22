package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T, options string) ([]MeterConfig, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "options.json")
	if err := os.WriteFile(path, []byte(options), 0o600); err != nil {
		t.Fatal(err)
	}
	return loadConfig(path)
}

func TestConfigDefaultsAndIncompleteMeters(t *testing.T) {
	got, err := load(t, `{"meters": [
		{"prm": "123", "token": "ccc"},
		{"prm": 456, "token": "ddd", "name": "Solar", "action": "reset", "production": true},
		{"prm": "", "token": "eee", "name": "Linky production", "action": "sync"},
		{"prm": "789"}
	], "costs": []}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []MeterConfig{
		{PRM: "123", Token: "ccc", Name: "Linky", Action: "sync"},
		{PRM: "456", Token: "ddd", Name: "Solar", Action: "reset", Production: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestConfigAssignsCostsToMeters(t *testing.T) {
	got, err := load(t, `{"meters": [
		{"prm": "1", "token": "t"},
		{"prm": "2", "token": "t"},
		{"prm": "2", "token": "t", "production": true}
	], "costs": [
		{"price": 0.1, "after": "06:30", "before": "22:00", "weekday": ["mon"], "start_date": "2024-01-01", "end_date": "2025-01-01"},
		{"price": 0.2, "prm": "2"},
		{"entity_id": "sensor.price", "production": true}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	shared := CostConfig{Price: price(0.1), After: "06:30", Before: "22:00", Weekday: []string{"mon"}, StartDate: "2024-01-01", EndDate: "2025-01-01"}
	want := [][]CostConfig{
		{shared},
		{shared, {Price: price(0.2)}},
		{{EntityID: "sensor.price"}},
	}
	for i := range want {
		if !reflect.DeepEqual(got[i].Costs, want[i]) {
			t.Errorf("meter %d: got %+v, want %+v", i, got[i].Costs, want[i])
		}
	}
}

func TestConfigErrors(t *testing.T) {
	withCost := func(cost string) string {
		return `{"meters": [{"prm": "1", "token": "t"}], "costs": [` + cost + `]}`
	}
	tests := []struct{ name, options, message string }{
		{"not JSON", `nope`, "cannot read user configuration"},
		{"duplicate meter", `{"meters": [{"prm": "1", "token": "a"}, {"prm": 1, "token": "b"}]}`, "configured multiple times in consumption mode"},
		{"price and entity", withCost(`{"price": 1, "entity_id": "sensor.a"}`), "cannot specify both"},
		{"no price", withCost(`{"after": "10:00"}`), "must specify either"},
		{"entity with hours", withCost(`{"entity_id": "sensor.a", "before": "10:00"}`), "cannot use time-based filters"},
		{"bad hour", withCost(`{"price": 1, "after": "25:00"}`), `invalid time "25:00"`},
		{"bad date", withCost(`{"price": 1, "end_date": "soon"}`), `invalid date "soon"`},
		{"bad weekday", withCost(`{"price": 1, "weekday": ["lundi"]}`), `invalid weekday "lundi"`},
	}
	for _, tt := range tests {
		_, err := load(t, tt.options)
		if err == nil || !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%s: got error %v, want it to contain %q", tt.name, err, tt.message)
		}
	}
}

func TestConfigMissingFile(t *testing.T) {
	if _, err := loadConfig(filepath.Join(t.TempDir(), "options.json")); err == nil {
		t.Error("a missing configuration must be an error")
	}
}

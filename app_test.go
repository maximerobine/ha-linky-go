package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newTestApp runs at 9:00 on January 1st, 2024.
func newTestApp(t *testing.T, ha *fakeHA, api *fakeConsoAPI, meters ...MeterConfig) *App {
	return &App{
		meters: meters, haURL: ha.wsURL(), haToken: haToken, consoURL: api.URL, csvDir: t.TempDir(),
		now: func() time.Time { return time.Date(2024, 1, 1, 9, 0, 0, 0, time.Local) },
	}
}

func meter(costs ...CostConfig) MeterConfig {
	return MeterConfig{PRM: testPRM, Token: testToken, Name: "Linky", Action: "sync", Costs: costs}
}

func answerNewYearsEve(endpoint, start, end string) (int, string) {
	if endpoint == "courbe_de_charge_consommation" {
		return 200, `{"v":"100","d":"2023-12-31 00:30:00","p":"PT30M"},{"v":"300","d":"2023-12-31 01:00:00","p":"PT30M"},
			{"v":"500","d":"2023-12-31 01:30:00","p":"PT30M"}`
	}
	return 400, `{"message":"no measure found for this usage point"}`
}

func assertStats(t *testing.T, ha *fakeHA, id string, want ...Statistic) {
	t.Helper()
	if got := ha.stats[id]; !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", id, got, want)
	}
}

func TestNewMeterImportsHistoryAndCosts(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	if err := newTestApp(t, ha, api, meter(CostConfig{Price: price(0.2)})).syncAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	assertStats(t, ha, "linky:"+testPRM,
		Statistic{"2023-12-31T00:00:00+01:00", 200, 200},
		Statistic{"2023-12-31T01:00:00+01:00", 500, 700})
	assertStats(t, ha, "linky:"+testPRM+"_cost",
		Statistic{"2023-12-31T00:00:00+01:00", 0.04, 0.04},
		Statistic{"2023-12-31T01:00:00+01:00", 0.1, 0.14})

	// Same metadata as ha-linky, so that both can work on the same statistics.
	want := map[string]map[string]any{
		"linky:" + testPRM: {
			"has_mean": false, "mean_type": 0.0, "has_sum": true, "name": "Linky", "source": "linky",
			"statistic_id": "linky:" + testPRM, "unit_of_measurement": "Wh", "unit_class": "energy",
		},
		"linky:" + testPRM + "_cost": {
			"has_mean": false, "mean_type": 0.0, "has_sum": true, "name": "Linky (costs)", "source": "linky",
			"statistic_id": "linky:" + testPRM + "_cost", "unit_of_measurement": "€", "unit_class": nil,
		},
	}
	if !reflect.DeepEqual(ha.meta, want) {
		t.Errorf("metadata:\n got %v\nwant %v", ha.meta, want)
	}
}

func TestNewMeterPrefersCSVHistory(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	m := meter()
	m.Production = true
	app := newTestApp(t, ha, api, m)
	csv := "debut;kW\n2020-01-01T00:00:00+01:00;1\n"
	if err := os.WriteFile(filepath.Join(app.csvDir, "historique_prod_"+testPRM+".csv"), []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.syncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertStats(t, ha, "linky_prod:"+testPRM, Statistic{"2020-01-01T00:00:00+01:00", 1000, 1000})
	if len(api.requests) > 0 {
		t.Errorf("unexpected API requests: %q", api.requests)
	}
}

func TestSyncContinuesExistingStatistics(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	energy := Statistic{"2023-12-30T23:00:00+01:00", 10, 5000}
	cost := Statistic{"2023-12-30T23:00:00+01:00", 1, 50}
	ha.stats["linky:"+testPRM] = []Statistic{energy}
	ha.stats["linky:"+testPRM+"_cost"] = []Statistic{cost}

	app := newTestApp(t, ha, api, meter(CostConfig{Price: price(1)}))
	app.now = func() time.Time { return time.Date(2024, 1, 2, 7, 0, 0, 0, time.Local) }
	// The last point starts at 23:00 here, while Home Assistant returns the start
	// of its day: 2 days and 8 hours ago is old enough in both cases.
	if err := app.syncAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	assertRequests(t, api, "courbe_de_charge_consommation 2023-12-31 2024-01-02")
	assertStats(t, ha, "linky:"+testPRM, energy,
		Statistic{"2023-12-31T00:00:00+01:00", 200, 5200},
		Statistic{"2023-12-31T01:00:00+01:00", 500, 5700})
	assertStats(t, ha, "linky:"+testPRM+"_cost", cost,
		Statistic{"2023-12-31T00:00:00+01:00", 0.2, 50.2},
		Statistic{"2023-12-31T01:00:00+01:00", 0.5, 50.7})
}

func TestSyncFindsOldStatistics(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, func(_, _, _ string) (int, string) { return 200, "" })
	ha.stats["linky:"+testPRM] = []Statistic{{"2023-10-01T00:00:00+02:00", 1, 1}}
	if err := newTestApp(t, ha, api, meter()).syncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertRequests(t, api,
		"courbe_de_charge_consommation 2023-12-25 2024-01-01",
		"consommation_quotidienne 2023-10-02 2023-12-25")
	if n := len(ha.stats["linky:"+testPRM]); n != 1 {
		t.Errorf("got %d statistics, want the existing one only", n)
	}
}

func TestSyncIsSkippedWhenNotNeeded(t *testing.T) {
	tests := map[string]struct {
		last string
		now  time.Time
	}{
		"up to date":       {"2023-12-31T00:00:00+01:00", time.Date(2024, 1, 1, 9, 0, 0, 0, time.Local)},
		"before 6 o'clock": {"2023-12-30T00:00:00+01:00", time.Date(2024, 1, 1, 5, 59, 0, 0, time.Local)},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
			ha.stats["linky:"+testPRM] = []Statistic{{tt.last, 1, 1}}
			app := newTestApp(t, ha, api, meter())
			app.now = func() time.Time { return tt.now }
			if err := app.syncAll(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(api.requests) > 0 {
				t.Errorf("unexpected API requests: %q", api.requests)
			}
		})
	}
}

func TestCostsFromEntityPrice(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	ha.units["sensor.price"] = "c€/kWh"
	ha.history["sensor.price"] = `[{"s":"unavailable","a":{},"lu":1703800000.5},{"s":"20","lu":1703890800.123},{"s":"50","lu":1703980800}]` // the last one is at 01:00 on the 31st
	if err := newTestApp(t, ha, api, meter(CostConfig{EntityID: "sensor.price"})).syncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertStats(t, ha, "linky:"+testPRM+"_cost",
		Statistic{"2023-12-31T00:00:00+01:00", 0.04, 0.04},
		Statistic{"2023-12-31T01:00:00+01:00", 0.25, 0.29})
}

func TestOneFailingMeterDoesNotStopTheOthers(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	bad := meter()
	bad.PRM = "222"
	err := newTestApp(t, ha, api, bad, meter()).syncAll(context.Background())
	if err == nil || !strings.Contains(err.Error(), "222") {
		t.Errorf("got error %v, want one about PRM 222", err)
	}
	if len(ha.stats["linky:"+testPRM]) == 0 {
		t.Error("the valid meter was not synchronized")
	}
}

func TestResetRemovesEnergyAndCosts(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	for _, id := range []string{"linky:1", "linky:1_cost", "linky_prod:1", "linky:2"} {
		ha.stats[id] = []Statistic{{"2023-10-01T00:00:00+02:00", 1, 1}}
	}
	app := newTestApp(t, ha, api, MeterConfig{PRM: "1", Action: "reset"}, MeterConfig{PRM: "2", Action: "sync"})
	if err := app.resetAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ha.stats) != 2 || ha.stats["linky_prod:1"] == nil || ha.stats["linky:2"] == nil {
		t.Errorf("remaining statistics: %v, want linky_prod:1 and linky:2", ha.stats)
	}
}

func TestHomeAssistantErrors(t *testing.T) {
	ha := newFakeHA(t)
	ctx := context.Background()
	if _, err := connectHA(ctx, ha.wsURL(), "wrong"); err == nil || !strings.Contains(err.Error(), "authenticate") {
		t.Errorf("wrong token: got error %v", err)
	}
	client, err := connectHA(ctx, ha.wsURL(), haToken)
	if err != nil {
		t.Fatal(err)
	}
	defer client.close()
	if err := client.call(ctx, map[string]any{"type": "nope"}, nil); err == nil || !strings.Contains(err.Error(), "Unknown command") {
		t.Errorf("failed command: got error %v", err)
	}
}

func TestNextSync(t *testing.T) {
	const offset = 75*time.Minute + 30*time.Second
	tests := map[string]string{
		"2024-01-01T00:00:00+01:00": "2024-01-01T07:15:30+01:00",
		"2024-01-01T07:15:30+01:00": "2024-01-01T10:15:30+01:00",
		"2024-01-01T23:00:00+01:00": "2024-01-02T07:15:30+01:00",
		"2024-03-30T12:00:00+01:00": "2024-03-31T07:15:30+02:00", // 23-hour day
	}
	for now, want := range tests {
		if got := nextSync(at(t, now, 0).Time, offset).Format(time.RFC3339); got != want {
			t.Errorf("after %s: got %s, want %s", now, got, want)
		}
	}
}

func TestSyncIgnoresStatisticsOlderThanAYear(t *testing.T) {
	ha, api := newFakeHA(t), newFakeConsoAPI(t, answerNewYearsEve)
	ha.stats["linky:"+testPRM] = []Statistic{{"2022-10-01T00:00:00+02:00", 1, 1}}
	if err := newTestApp(t, ha, api, meter()).syncAll(context.Background()); err != nil {
		t.Errorf("got error %v, which would restart the container in a loop", err)
	}
	if len(api.requests) > 0 {
		t.Errorf("unexpected API requests: %q", api.requests)
	}
}

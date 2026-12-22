package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testPRM = "11111111111111"

// testToken is shaped like a Conso API token, which is a JWT.
var testToken = "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":["`+testPRM+`"]}`)) + ".c2ln"

// fakeConsoAPI answers with a status and a list of points, or an error body
// when the status is not 200. It records "endpoint start end" in requests.
type fakeConsoAPI struct {
	*httptest.Server
	requests []string
	answer   func(endpoint, start, end string) (int, string)
}

func newFakeConsoAPI(t *testing.T, answer func(endpoint, start, end string) (int, string)) *fakeConsoAPI {
	api := &fakeConsoAPI{answer: answer}
	api.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer "+testToken || q.Get("pointId") != testPRM ||
			!strings.HasPrefix(r.UserAgent(), "github.com/maximerobine/ha-linky-go/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		endpoint := strings.TrimPrefix(r.URL.Path, "/api/")
		api.requests = append(api.requests, strings.Join([]string{endpoint, q.Get("dateDebut"), q.Get("dateFin")}, " "))
		status, body := api.answer(endpoint, q.Get("dateDebut"), q.Get("dateFin"))
		w.WriteHeader(status)
		if status == http.StatusOK {
			body = `{"idPrm":"11111111111111","etapeMetier":"BRUT","periode":{"dateDebut":"","dateFin":""},"modeCalcul":"MESURE",` +
				`"grandeur":[{"grandeurMetier":"CONS","grandeurPhysique":"PA","unite":"W","points":[` + body + `],"calendrier":[]}],"contexte":[]}`
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(api.Close)
	return api
}

func newTestLinky(t *testing.T, api *fakeConsoAPI, production bool) *LinkyClient {
	t.Helper()
	client, err := newLinkyClient(api.URL, testToken, testPRM, production)
	if err != nil {
		t.Fatal(err)
	}
	client.now = func() time.Time { return time.Date(2024, 1, 1, 9, 0, 0, 0, time.Local) }
	return client
}

func assertRequests(t *testing.T, api *fakeConsoAPI, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(api.requests, want) {
		t.Errorf("requests:\n got %q\nwant %q", api.requests, want)
	}
}

const twoHalfHours = `{"v":"100","d":"2023-12-31 00:30:00","p":"PT30M","n":"B","iv":"0","ec":"0"},
	{"v":null,"d":"2023-12-31 01:00:00","p":"PT30M","n":"B","iv":"0","ec":"0"}`

func TestEnergyDataFetchesOneYearWithoutFirstDay(t *testing.T) {
	api := newFakeConsoAPI(t, func(endpoint, start, end string) (int, string) {
		if endpoint == "courbe_de_charge_consommation" {
			return 200, twoHalfHours
		}
		return 200, `{"v":"2000","d":"` + start + `"}`
	})
	got := newTestLinky(t, api, false).energyData(context.Background(), time.Time{})

	assertRequests(t, api,
		"courbe_de_charge_consommation 2023-12-25 2024-01-01",
		"consommation_quotidienne 2023-06-29 2023-12-25",
		"consommation_quotidienne 2023-01-01 2023-06-29")
	assertPoints(t, got, []DataPoint{
		at(t, "2023-01-01T00:00:00+01:00", 2000),
		at(t, "2023-06-29T00:00:00+02:00", 2000),
		at(t, "2023-12-31T00:00:00+01:00", 100),
		at(t, "2023-12-31T00:30:00+01:00", 0),
	})
}

func TestEnergyDataStopsAtFirstDay(t *testing.T) {
	tests := []struct {
		name     string
		firstDay time.Time
		want     []string
	}{
		{"old", time.Date(2023, 7, 28, 0, 0, 0, 0, time.Local), []string{
			"courbe_de_charge_production 2023-12-25 2024-01-01",
			"production_quotidienne 2023-07-28 2023-12-25"}},
		{"a week ago", time.Date(2023, 12, 25, 0, 0, 0, 0, time.Local), []string{
			"courbe_de_charge_production 2023-12-25 2024-01-01"}},
		{"recent", time.Date(2023, 12, 31, 0, 0, 0, 0, time.Local), []string{
			"courbe_de_charge_production 2023-12-31 2024-01-01"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeConsoAPI(t, func(_, _, _ string) (int, string) { return 200, "" })
			newTestLinky(t, api, true).energyData(context.Background(), tt.firstDay)
			assertRequests(t, api, tt.want...)
		})
	}
}

func TestEnergyDataFallsBackToDailyDataWithoutLoadCurve(t *testing.T) {
	api := newFakeConsoAPI(t, func(endpoint, start, end string) (int, string) {
		if endpoint == "courbe_de_charge_consommation" {
			return 500, `{"status":500,"message":"oops"}`
		}
		return 200, `{"v":"2000","d":"` + start + `"}`
	})
	got := newTestLinky(t, api, false).energyData(context.Background(), time.Date(2023, 12, 1, 0, 0, 0, 0, time.Local))

	assertRequests(t, api,
		"courbe_de_charge_consommation 2023-12-25 2024-01-01",
		"consommation_quotidienne 2023-12-01 2024-01-01")
	assertPoints(t, got, []DataPoint{at(t, "2023-12-01T00:00:00+01:00", 2000)})
}

func TestEnergyDataKeepsRecentDataWhenHistoryIsUnavailable(t *testing.T) {
	api := newFakeConsoAPI(t, func(endpoint, start, end string) (int, string) {
		if endpoint == "courbe_de_charge_consommation" {
			return 200, twoHalfHours
		}
		return 400, `{"status":400,"message":"The Enedis API returned an error","error":{"error":"x","error_description":"no measure found for this usage point"}}`
	})
	got := newTestLinky(t, api, false).energyData(context.Background(), time.Time{})
	if len(got) != 2 || len(api.requests) != 2 {
		t.Errorf("got %d points in %d requests, want 2 points in 2 requests", len(got), len(api.requests))
	}
}

func TestIsHistoryLimit(t *testing.T) {
	tests := map[string]bool{
		`{"message":"The Enedis API returned an error","error":{"error":"x","error_description":"no measure found for this usage point"}}`: true,
		`{"error":"x","error_description":"The start date must be greater than the history deadline."}`:                                    true,
		`{"message":"The requested period cannot be anterior to the meter's last activation date"}`:                                        true,
		`{"message":"The Enedis API returned an error","error":{"error_description":"La date de fin est invalide"}}`:                       false,
		`<html>`: false,
	}
	for body, want := range tests {
		if got := isHistoryLimit(&apiError{Status: 400, Body: []byte(body)}); got != want {
			t.Errorf("%s: got %v, want %v", body, got, want)
		}
	}
	if isHistoryLimit(context.DeadlineExceeded) {
		t.Error("a network error is not a history limit")
	}
}

func TestIntervalOfLoadCurvePoints(t *testing.T) {
	tests := map[string]time.Duration{
		"PT30M": 30 * time.Minute, "PT60M": time.Hour, "PT1H": time.Hour,
		"PT1H30M": 90 * time.Minute, "P1D": 24 * time.Hour, "20": 20 * time.Minute,
		"": time.Minute,
	}
	for input, want := range tests {
		if got := parseInterval(input); got != want {
			t.Errorf("%q: got %v, want %v", input, got, want)
		}
	}
}

func TestLinkyTokenMustMatchPRM(t *testing.T) {
	for _, tt := range []struct{ token, prm string }{
		{"", testPRM}, {"a.b", testPRM}, {"a.%%.c", testPRM}, {"e30.e30.c2ln", testPRM}, {testToken, "222"},
	} {
		if _, err := newLinkyClient("", tt.token, tt.prm, false); err == nil {
			t.Errorf("token %q with PRM %s: want an error", tt.token, tt.prm)
		}
	}
}

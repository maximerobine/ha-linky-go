package main

import (
	"os"
	"testing"
	"time"
	_ "time/tzdata"
)

// Every expectation in the test suite is written in French local time.
func TestMain(m *testing.M) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err)
	}
	time.Local = paris
	os.Exit(m.Run())
}

// at builds a point from an RFC 3339 date.
func at(t *testing.T, date string, value float64) DataPoint {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, date)
	if err != nil {
		t.Fatal(err)
	}
	return DataPoint{Time: parsed.In(time.Local), Value: value}
}

func assertPoints(t *testing.T, got, want []DataPoint) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d points %v, want %d points %v", len(got), got, len(want), want)
	}
	for i := range want {
		if !got[i].Time.Equal(want[i].Time) || got[i].Value != want[i].Value {
			t.Errorf("point %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

package main

import (
	"reflect"
	"testing"
	"time"
)

func TestParseTime(t *testing.T) {
	tests := map[string]string{
		"2026-04-01 00:30:00":       "2026-04-01T00:30:00+02:00", // load curve
		"2026-01-15":                "2026-01-15T00:00:00+01:00", // daily data and config dates
		"2024-7-1":                  "2024-07-01T00:00:00+02:00",
		"2024/07/01":                "2024-07-01T00:00:00+02:00",
		"2024-01-01T10:00:00":       "2024-01-01T10:00:00+01:00",
		"2024-01-01T10:00":          "2024-01-01T10:00:00+01:00",
		"2022-07-08T01:00:00+02:00": "2022-07-08T01:00:00+02:00", // Enedis CSV export
		"2024-01-01T10:00:00.000Z":  "2024-01-01T11:00:00+01:00",
		"2026-10-25 02:30:00":       "2026-10-25T02:30:00+02:00", // ambiguous: first occurrence
	}
	for input, want := range tests {
		got, err := parseTime(input)
		if err != nil {
			t.Errorf("%q: %v", input, err)
			continue
		}
		if s := got.Format(time.RFC3339); s != want {
			t.Errorf("%q: got %s, want %s", input, s, want)
		}
	}

	if _, err := parseTime("tomorrow"); err == nil {
		t.Error("an unreadable date must be an error")
	}
}

func TestGroupByHourAveragesAndRounds(t *testing.T) {
	got := groupByHour([]DataPoint{
		at(t, "2023-12-31T00:00:00+01:00", 100),
		at(t, "2023-12-31T00:20:00+01:00", 100),
		at(t, "2023-12-31T00:40:00+01:00", 101),
		at(t, "2023-12-31T01:30:00+01:00", 500),
	})
	assertPoints(t, got, []DataPoint{
		at(t, "2023-12-31T00:00:00+01:00", 100.33),
		at(t, "2023-12-31T01:00:00+01:00", 500),
	})
}

func TestGroupByHourKeepsBothOccurrencesOfTheRepeatedHour(t *testing.T) {
	got := groupByHour([]DataPoint{
		at(t, "2026-10-25T02:30:00+02:00", 10),
		at(t, "2026-10-25T02:30:00+01:00", 20),
	})
	assertPoints(t, got, []DataPoint{
		at(t, "2026-10-25T02:00:00+02:00", 10),
		at(t, "2026-10-25T02:00:00+01:00", 20),
	})
}

func TestToStatisticsAccumulatesFromThePreviousSum(t *testing.T) {
	got := toStatistics([]DataPoint{
		at(t, "2023-06-29T00:00:00+02:00", 2000),
		at(t, "2023-12-31T00:00:00+01:00", 200),
	}, 500)
	want := []Statistic{
		{Start: "2023-06-29T00:00:00+02:00", State: 2000, Sum: 2500},
		{Start: "2023-12-31T00:00:00+01:00", State: 200, Sum: 2700},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

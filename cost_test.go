package main

import "testing"

func price(p float64) *float64 { return &p }

func TestCostDates(t *testing.T) {
	got := computeCosts([]DataPoint{
		at(t, "2024-01-15T00:00:00+01:00", 1000),
		at(t, "2024-01-16T00:00:00+01:00", 2000),
		at(t, "2024-01-17T00:00:00+01:00", 3000),
		at(t, "2024-01-18T00:00:00+01:00", 4000),
		at(t, "2024-01-19T00:00:00+01:00", 5000),
	}, []CostConfig{
		{Price: price(0.1), EndDate: "2024-01-16"},
		{Price: price(1), StartDate: "2024-01-17", EndDate: "2024-01-19"},
		{Price: price(10), StartDate: "2024-01-19"},
	}, nil)
	assertPoints(t, got, []DataPoint{
		at(t, "2024-01-15T00:00:00+01:00", 0.1),
		at(t, "2024-01-17T00:00:00+01:00", 3),
		at(t, "2024-01-18T00:00:00+01:00", 4),
		at(t, "2024-01-19T00:00:00+01:00", 50),
	})
}

func TestCostWeekdays(t *testing.T) {
	got := computeCosts([]DataPoint{
		at(t, "2024-01-01T00:00:00+01:00", 1000), // Monday
		at(t, "2024-01-02T00:00:00+01:00", 2000),
		at(t, "2024-01-03T00:00:00+01:00", 3000),
	}, []CostConfig{
		{Price: price(2), Weekday: []string{"mon", "sun"}},
		{Price: price(10), Weekday: []string{"wed", "thu"}},
	}, nil)
	assertPoints(t, got, []DataPoint{
		at(t, "2024-01-01T00:00:00+01:00", 2),
		at(t, "2024-01-03T00:00:00+01:00", 30),
	})
}

func TestCostHoursAndMinutes(t *testing.T) {
	got := computeCosts([]DataPoint{
		at(t, "2024-01-01T01:00:00+01:00", 1000),
		at(t, "2024-01-01T01:30:00+01:00", 2000),
		at(t, "2024-01-01T02:00:00+01:00", 3000),
		at(t, "2024-01-01T02:30:00+01:00", 4000),
		at(t, "2024-01-01T23:30:00+01:00", 1000),
	}, []CostConfig{
		{Price: price(0.1), Before: "01:30"},
		{Price: price(0.2), After: "01:30", Before: "02:30"},
		{Price: price(5), After: "22:00", Before: "24:00"},
	}, nil)
	assertPoints(t, got, []DataPoint{
		at(t, "2024-01-01T01:00:00+01:00", 0.1),
		at(t, "2024-01-01T01:30:00+01:00", 0.4),
		at(t, "2024-01-01T02:00:00+01:00", 0.6),
		at(t, "2024-01-01T23:30:00+01:00", 5),
	})
}

func TestCostFirstMatchingConfigWins(t *testing.T) {
	got := computeCosts(
		[]DataPoint{at(t, "2024-01-01T01:00:00+01:00", 1000)},
		[]CostConfig{{Price: price(1)}, {Price: price(2)}}, nil)
	assertPoints(t, got, []DataPoint{at(t, "2024-01-01T01:00:00+01:00", 1)})
}

func TestCostRoundsToTenthsOfCents(t *testing.T) {
	got := computeCosts(
		[]DataPoint{at(t, "2024-01-01T01:00:00+01:00", 333)},
		[]CostConfig{{Price: price(0.2516)}}, nil) // 83.7828 m€
	assertPoints(t, got, []DataPoint{at(t, "2024-01-01T01:00:00+01:00", 0.084)})
}

func TestCostFromEntityUsesLatestKnownPrice(t *testing.T) {
	history := EntityHistory{"sensor.price": {
		{Time: at(t, "2024-01-01T08:00:00+01:00", 0).Time, Value: 0.1},
		{Time: at(t, "2024-01-01T12:00:00+01:00", 0).Time, Value: 0.2},
	}}
	got := computeCosts([]DataPoint{
		at(t, "2024-01-01T06:00:00+01:00", 1000), // no price known yet: skipped
		at(t, "2024-01-01T11:30:00+01:00", 1000),
		at(t, "2024-01-01T12:00:00+01:00", 2000),
	}, []CostConfig{{EntityID: "sensor.price"}}, history)
	assertPoints(t, got, []DataPoint{
		at(t, "2024-01-01T11:30:00+01:00", 0.1),
		at(t, "2024-01-01T12:00:00+01:00", 0.4),
	})
}

func TestCostEntityUnits(t *testing.T) {
	tests := []struct {
		unit  string
		value float64
	}{
		{"", 0.2},
		{"€/kWh", 0.2},
		{"EUR/kWh", 0.2},
		{"c€/kWh", 20},
		{"cent/kWh", 20},
		{"¢/kWh", 20},
		{"EUR/MWh", 200},
		{"€/MWh", 200},
		{"c€/MWh", 20000}, // ha-linky divides these by 100 only
		{"cent/MWh", 20000},
	}
	for _, tt := range tests {
		history := EntityHistory{"sensor.price": {
			{Time: at(t, "2024-01-01T00:00:00+01:00", 0).Time, Value: tt.value, Unit: tt.unit},
		}}
		got := computeCosts([]DataPoint{at(t, "2024-01-01T06:00:00+01:00", 1000)},
			[]CostConfig{{EntityID: "sensor.price"}}, history)
		if len(got) != 1 || got[0].Value != 0.2 {
			t.Errorf("unit %q: got %v, want 0.2 €", tt.unit, got)
		}
	}
}

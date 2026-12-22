package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// CostConfig is a tariff: a fixed price or a price entity, and when it applies.
type CostConfig struct {
	Price     *float64
	EntityID  string
	After     string
	Before    string
	Weekday   []string
	StartDate string
	EndDate   string
}

// EntityPrice is a past state of a Home Assistant price entity.
type EntityPrice struct {
	Time  time.Time
	Value float64
	Unit  string
}

// EntityHistory holds past prices by entity ID, oldest first.
type EntityHistory map[string][]EntityPrice

const dayMonthYear = "02/01/2006"

// computeCosts prices each point with the first matching tariff. Points
// without a tariff or without a known price are left out.
func computeCosts(energy []DataPoint, configs []CostConfig, history EntityHistory) []DataPoint {
	var costs []DataPoint
	for _, point := range energy {
		i := slices.IndexFunc(configs, func(c CostConfig) bool { return c.matches(point.Time) })
		if i < 0 {
			continue
		}
		price, ok := configs[i].priceAt(point.Time, history)
		if !ok {
			continue
		}
		// €/kWh * Wh = m€, rounded before the conversion to €
		costs = append(costs, DataPoint{Time: point.Time, Value: math.Round(price*point.Value) / 1000})
	}

	if len(costs) == 0 {
		infof("No cost computed for the %d points. No matching cost configuration found (out of %d)", len(energy), len(configs))
	} else {
		infof("Successfully computed the cost of %d data points from %s to %s", len(costs),
			costs[0].Time.Format(dayMonthYear), costs[len(costs)-1].Time.Format(dayMonthYear))
	}
	return costs
}

// matches tells if the tariff applies at t. The configuration has already been
// validated, so parsing cannot fail here.
func (c CostConfig) matches(t time.Time) bool {
	if c.StartDate != "" {
		if start, _ := parseTime(c.StartDate); t.Before(start) {
			return false
		}
	}
	if c.EndDate != "" {
		if end, _ := parseTime(c.EndDate); !t.Before(end) {
			return false
		}
	}
	if len(c.Weekday) > 0 && !slices.Contains(c.Weekday, strings.ToLower(t.Format("Mon"))) {
		return false
	}
	minutes := t.Hour()*60 + t.Minute()
	if c.After != "" {
		if after, _ := parseClock(c.After); minutes < after {
			return false
		}
	}
	if c.Before != "" {
		if before, _ := parseClock(c.Before); minutes >= before {
			return false
		}
	}
	return true
}

func (c CostConfig) priceAt(t time.Time, history EntityHistory) (float64, bool) {
	if c.EntityID == "" {
		return *c.Price, true
	}
	var price float64
	found := false
	for _, p := range history[c.EntityID] {
		if p.Time.After(t) {
			break
		}
		price, found = p.perKWh(), true
	}
	return price, found
}

// perKWh converts the price to €/kWh.
func (p EntityPrice) perKWh() float64 {
	unit := strings.ToLower(p.Unit)
	price := p.Value
	if strings.Contains(unit, "c€") || strings.Contains(unit, "cent") || strings.Contains(unit, "¢") {
		price /= 100
	}
	if strings.Contains(unit, "/mwh") {
		price /= 1000
	}
	return price
}

// parseClock reads a "HH:MM" time and returns the minutes since midnight.
func parseClock(s string) (int, error) {
	var hours, minutes int
	if _, err := fmt.Sscanf(s, "%d:%d", &hours, &minutes); err != nil ||
		hours < 0 || minutes < 0 || minutes > 59 || hours*60+minutes > 24*60 {
		return 0, fmt.Errorf("invalid time %q, expected HH:MM", s)
	}
	return hours*60 + minutes, nil
}

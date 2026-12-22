package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// DataPoint is a measure (in W or Wh) or a cost (in €) for the interval that
// starts at Time.
type DataPoint struct {
	Time  time.Time
	Value float64
}

// Statistic is a data point in the format of Home Assistant's recorder.
type Statistic struct {
	Start string  `json:"start"`
	State float64 `json:"state"`
	Sum   float64 `json:"sum"`
}

var localLayouts = []string{
	"2006-1-2 15:04:05",
	"2006-1-2T15:04:05",
	"2006-1-2 15:04",
	"2006-1-2T15:04",
	"2006-1-2",
}

// parseTime reads the date formats found in the API, the CSV exports and the
// configuration. Dates without an offset are in local time, and the first
// occurrence is used for the hour repeated when daylight saving time ends.
func parseTime(s string) (time.Time, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(s), "/", "-")
	if t, err := time.Parse(time.RFC3339, normalized); err == nil {
		return t.In(time.Local), nil
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, normalized, time.Local); err == nil {
			if earlier := t.Add(-time.Hour); earlier.Hour() == t.Hour() {
				return earlier, nil
			}
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q", s)
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func startOfHour(t time.Time) time.Time {
	return t.Add(-time.Duration(t.Minute())*time.Minute -
		time.Duration(t.Second())*time.Second -
		time.Duration(t.Nanosecond()))
}

// groupByHour averages the points of each hour, because Home Assistant only
// stores hourly statistics. Averaging W over an hour gives Wh.
func groupByHour(points []DataPoint) []DataPoint {
	var hours []DataPoint
	var counts []int
	index := make(map[int64]int)

	for _, p := range points {
		hour := startOfHour(p.Time)
		i, ok := index[hour.Unix()]
		if !ok {
			i = len(hours)
			index[hour.Unix()] = i
			hours = append(hours, DataPoint{Time: hour})
			counts = append(counts, 0)
		}
		hours[i].Value += p.Value
		counts[i]++
	}
	for i := range hours {
		hours[i].Value = math.Round(100*hours[i].Value/float64(counts[i])) / 100
	}
	return hours
}

// toStatistics adds a running total to the points, starting from previousSum.
func toStatistics(points []DataPoint, previousSum float64) []Statistic {
	stats := make([]Statistic, len(points))
	sum := previousSum
	for i, p := range points {
		sum += p.Value
		stats[i] = Statistic{Start: p.Time.Format("2006-01-02T15:04:05-07:00"), State: p.Value, Sum: sum}
	}
	return stats
}

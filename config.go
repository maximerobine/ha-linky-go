package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

// MeterConfig is a meter to synchronize, with the tariffs that apply to it.
type MeterConfig struct {
	PRM        string
	Token      string
	Name       string
	Action     string // "sync" or "reset"
	Production bool
	Costs      []CostConfig
}

func (m MeterConfig) kind() string {
	if m.Production {
		return "production"
	}
	return "consumption"
}

// prmString accepts numbers too, as quotes around a PRM are easily forgotten.
type prmString string

func (p *prmString) UnmarshalJSON(data []byte) error {
	var number json.Number // also accepts quoted numbers
	if err := json.Unmarshal(data, &number); err == nil {
		*p = prmString(number)
		return nil
	}
	return json.Unmarshal(data, (*string)(p))
}

type options struct {
	Meters []struct {
		PRM        prmString `json:"prm"`
		Token      string    `json:"token"`
		Name       string    `json:"name"`
		Action     string    `json:"action"`
		Production bool      `json:"production"`
	} `json:"meters"`
	Costs []struct {
		Price      *float64  `json:"price"`
		EntityID   string    `json:"entity_id"`
		PRM        prmString `json:"prm"`
		Production bool      `json:"production"`
		After      string    `json:"after"`
		Before     string    `json:"before"`
		Weekday    []string  `json:"weekday"`
		StartDate  string    `json:"start_date"`
		EndDate    string    `json:"end_date"`
	} `json:"costs"`
}

// loadConfig reads an options.json file in the format of ha-linky. Meters
// without a PRM or a token are ignored.
func loadConfig(path string) ([]MeterConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read user configuration: %w", err)
	}
	var opts options
	if err := json.Unmarshal(data, &opts); err != nil {
		return nil, fmt.Errorf("cannot read user configuration: %s: %w", path, err)
	}

	var meters []MeterConfig
	for _, m := range opts.Meters {
		if m.PRM == "" || m.Token == "" {
			continue
		}
		meter := MeterConfig{PRM: string(m.PRM), Token: m.Token, Name: m.Name, Action: "sync", Production: m.Production}
		if meter.Name == "" {
			meter.Name = "Linky"
		}
		if m.Action == "reset" {
			meter.Action = "reset"
		}
		if slices.ContainsFunc(meters, func(other MeterConfig) bool {
			return other.PRM == meter.PRM && other.Production == meter.Production
		}) {
			return nil, fmt.Errorf("PRM %s is configured multiple times in %s mode", meter.PRM, meter.kind())
		}

		for _, c := range opts.Costs {
			if c.Production != m.Production || (c.PRM != "" && c.PRM != m.PRM) {
				continue
			}
			cost := CostConfig{
				Price: c.Price, EntityID: c.EntityID,
				After: c.After, Before: c.Before, Weekday: c.Weekday,
				StartDate: c.StartDate, EndDate: c.EndDate,
			}
			if err := cost.validate(); err != nil {
				return nil, fmt.Errorf("cost configuration error for PRM %s: %w", meter.PRM, err)
			}
			meter.Costs = append(meter.Costs, cost)
		}
		meters = append(meters, meter)
	}
	return meters, nil
}

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func (c CostConfig) validate() error {
	hasPrice := c.Price != nil && *c.Price != 0
	hasEntity := c.EntityID != ""
	switch {
	case hasPrice && hasEntity:
		return errors.New("cannot specify both 'price' and 'entity_id' in the same configuration item, choose one or the other")
	case !hasPrice && !hasEntity:
		return errors.New("you must specify either 'price' or 'entity_id' in each cost configuration item")
	case hasEntity && (c.After != "" || c.Before != "" || len(c.Weekday) > 0):
		return errors.New("cannot use time-based filters ('after', 'before', 'weekday') with 'entity_id'")
	}

	for _, clock := range []string{c.After, c.Before} {
		if clock != "" {
			if _, err := parseClock(clock); err != nil {
				return err
			}
		}
	}
	for _, date := range []string{c.StartDate, c.EndDate} {
		if date != "" {
			if _, err := parseTime(date); err != nil {
				return err
			}
		}
	}
	for _, day := range c.Weekday {
		if !slices.Contains(weekdays, day) {
			return fmt.Errorf("invalid weekday %q, expected one of %v", day, weekdays)
		}
	}
	return nil
}

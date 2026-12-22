package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// App synchronizes the configured meters with Home Assistant.
type App struct {
	meters   []MeterConfig
	haURL    string
	haToken  string
	consoURL string
	csvDir   string
	now      func() time.Time
}

// resetAll removes the statistics of the meters whose action is "reset".
func (a *App) resetAll(ctx context.Context) error {
	return a.forEach(ctx, "reset", func(ha *HAClient, m MeterConfig) error {
		m.log().Warn("removing all statistics")
		if err := ha.clearStatistics(ctx, m.energyID(), m.costID()); err != nil {
			return err
		}
		m.log().Info("statistics removed")
		return nil
	})
}

// syncAll imports the history of new meters, and the missing data of the others.
func (a *App) syncAll(ctx context.Context) error {
	return a.forEach(ctx, "sync", func(ha *HAClient, m MeterConfig) error {
		m.log().Info("sync started")
		known, err := ha.hasStatistic(ctx, m.energyID())
		if err != nil {
			return err
		}
		if known {
			return a.syncMeter(ctx, ha, m)
		}
		return a.importMeter(ctx, ha, m)
	})
}

// forEach connects to Home Assistant and runs f for the meters with the given
// action. A failing meter does not prevent the next ones from running.
func (a *App) forEach(ctx context.Context, action string, f func(*HAClient, MeterConfig) error) error {
	var meters []MeterConfig
	for _, m := range a.meters {
		if m.Action == action {
			meters = append(meters, m)
		}
	}
	if len(meters) == 0 {
		return nil
	}

	ha, err := connectHA(ctx, a.haURL, a.haToken)
	if err != nil {
		return err
	}
	defer ha.close()

	var errs []error
	for _, m := range meters {
		if err := f(ha, m); err != nil {
			errs = append(errs, fmt.Errorf("%s failed for PRM %s (%s): %w", action, m.PRM, m.kind(), err))
		}
	}
	return errors.Join(errs...)
}

// importMeter imports the CSV history of a new meter, or else what the API has.
func (a *App) importMeter(ctx context.Context, ha *HAClient, m MeterConfig) error {
	m.log().Info("new meter, importing its history")
	energy, err := readHistory(a.csvDir, m.PRM, m.Production)
	if err != nil {
		return err
	}
	if len(energy) == 0 {
		if energy, err = a.fetchEnergy(ctx, m, time.Time{}); err != nil {
			return err
		}
	}
	if len(energy) == 0 {
		m.log().Warn("no history found")
		return nil
	}

	if err := ha.saveEnergy(ctx, m, toStatistics(groupByHour(energy), 0)); err != nil {
		return err
	}
	if costs := a.costs(ctx, ha, m, energy); len(costs) > 0 {
		return ha.saveCosts(ctx, m, toStatistics(groupByHour(costs), 0))
	}
	return nil
}

// syncMeter adds the data that follows the existing statistics of a meter.
func (a *App) syncMeter(ctx context.Context, ha *HAClient, m MeterConfig) error {
	last, err := ha.findLastStatistic(ctx, m.energyID(), a.now())
	if err != nil {
		return err
	}
	if last == nil {
		m.log().Warn("cannot sync, no statistic found over the last year in Home Assistant")
		return nil
	}

	// The data of a day is available the next morning.
	if now := a.now(); !last.Start.Before(now.AddDate(0, 0, -2)) || now.Hour() < 6 {
		m.log().Info("nothing to sync", "last_day", isoDate(last.Start))
		return nil
	}
	energy, err := a.fetchEnergy(ctx, m, last.Start.AddDate(0, 0, 1))
	if err != nil || len(energy) == 0 {
		return err
	}

	if err := ha.saveEnergy(ctx, m, toStatistics(groupByHour(energy), last.Sum)); err != nil {
		return err
	}
	costs := a.costs(ctx, ha, m, energy)
	if len(costs) == 0 {
		return nil
	}
	previousCost := 0.0
	known, err := ha.hasStatistic(ctx, m.costID())
	if err != nil {
		return err
	}
	if known {
		lastCost, err := ha.findLastStatistic(ctx, m.costID(), a.now())
		if err != nil {
			return err
		}
		if lastCost != nil {
			previousCost = lastCost.Sum
		}
	}
	return ha.saveCosts(ctx, m, toStatistics(groupByHour(costs), previousCost))
}

func (a *App) fetchEnergy(ctx context.Context, m MeterConfig, firstDay time.Time) ([]DataPoint, error) {
	client, err := newLinkyClient(a.consoURL, m.Token, m.PRM, m.Production)
	if err != nil {
		return nil, err
	}
	defer client.http.CloseIdleConnections()
	client.now = a.now
	return client.energyData(ctx, firstDay), nil
}

// costs computes the cost of the energy with the tariffs of the meter, after
// reading the past prices of the entities they use.
func (a *App) costs(ctx context.Context, ha *HAClient, m MeterConfig, energy []DataPoint) []DataPoint {
	if len(m.Costs) == 0 {
		return nil
	}
	history := EntityHistory{}
	from, to := energy[0].Time.AddDate(0, 0, -1), energy[len(energy)-1].Time.AddDate(0, 0, 1)
	for _, c := range m.Costs {
		if _, done := history[c.EntityID]; done || c.EntityID == "" {
			continue
		}
		prices, err := ha.entityPrices(ctx, c.EntityID, from, to)
		if err != nil {
			m.log().Warn("cannot fetch the prices of an entity", "entity", c.EntityID, "error", err)
		}
		history[c.EntityID] = prices
	}
	costs := computeCosts(energy, m.Costs, history)
	if len(costs) == 0 {
		m.log().Warn("no cost computed, no tariff or price matches", "points", len(energy), "tariffs", len(m.Costs))
	}
	return costs
}

// nextSync returns the first time after now that is offset after 6:00 or 9:00.
// The second one is there in case the data was not available at the first one.
func nextSync(now time.Time, offset time.Duration) time.Time {
	for day := 0; ; day++ {
		for _, hour := range []int{6, 9} {
			t := time.Date(now.Year(), now.Month(), now.Day()+day, hour, 0, int(offset.Seconds()), 0, now.Location())
			if t.After(now) {
				return t
			}
		}
	}
}

func (a *App) hasMeterToSync() bool {
	return slices.ContainsFunc(a.meters, func(m MeterConfig) bool { return m.Action == "sync" })
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Clearing or listing statistics can take minutes on a large database.
const haTimeout = 10 * time.Minute

// HAClient is a connection to the websocket API of Home Assistant.
type HAClient struct {
	conn   *websocket.Conn
	lastID int
}

func connectHA(ctx context.Context, url, token string) (*HAClient, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, fmt.Errorf("connection with Home Assistant failed: %w", err)
	}
	conn.SetReadLimit(-1) // some answers cover all entities

	var message struct {
		Type string `json:"type"`
	}
	if err = wsjson.Read(ctx, conn, &message); err == nil && message.Type == "auth_required" {
		if err = wsjson.Write(ctx, conn, map[string]string{"type": "auth", "access_token": token}); err == nil {
			err = wsjson.Read(ctx, conn, &message)
		}
	}
	if err == nil && message.Type != "auth_ok" {
		err = errors.New(message.Type)
	}
	if err != nil {
		conn.CloseNow()
		return nil, fmt.Errorf("cannot authenticate with Home Assistant: %w", err)
	}
	slog.Debug("connected to Home Assistant")
	return &HAClient{conn: conn}, nil
}

func (c *HAClient) close() {
	c.conn.Close(websocket.StatusNormalClosure, "")
	slog.Debug("disconnected from Home Assistant")
}

// call sends a command and decodes its result, unless result is nil.
func (c *HAClient) call(ctx context.Context, command map[string]any, result any) error {
	ctx, cancel := context.WithTimeout(ctx, haTimeout)
	defer cancel()

	c.lastID++
	command["id"] = c.lastID
	if err := wsjson.Write(ctx, c.conn, command); err != nil {
		return fmt.Errorf("cannot send %s to Home Assistant: %w", command["type"], err)
	}

	var response struct {
		ID      int             `json:"id"`
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	for response.ID != c.lastID {
		if err := wsjson.Read(ctx, c.conn, &response); err != nil {
			return fmt.Errorf("no answer from Home Assistant to %s: %w", command["type"], err)
		}
	}
	if !response.Success {
		return fmt.Errorf("Home Assistant returned an error to %s: %s", command["type"], response.Error)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(response.Result, result)
}

// The identifiers are those of ha-linky, to continue its statistics.
func (m MeterConfig) statisticSource() string {
	if m.Production {
		return "linky_prod"
	}
	return "linky"
}

func (m MeterConfig) energyID() string { return m.statisticSource() + ":" + m.PRM }
func (m MeterConfig) costID() string   { return m.energyID() + "_cost" }

func (c *HAClient) saveEnergy(ctx context.Context, m MeterConfig, stats []Statistic) error {
	return c.saveStatistics(ctx, m, m.energyID(), m.Name, "Wh", "energy", stats)
}

func (c *HAClient) saveCosts(ctx context.Context, m MeterConfig, stats []Statistic) error {
	return c.saveStatistics(ctx, m, m.costID(), m.Name+" (costs)", "€", nil, stats)
}

func (c *HAClient) saveStatistics(ctx context.Context, m MeterConfig, id, name, unit string, unitClass any, stats []Statistic) error {
	err := c.call(ctx, map[string]any{
		"type": "recorder/import_statistics",
		"metadata": map[string]any{
			"has_mean":            false, // replaced by mean_type since Home Assistant 2025.11
			"mean_type":           0,
			"has_sum":             true,
			"name":                name,
			"source":              m.statisticSource(),
			"statistic_id":        id,
			"unit_of_measurement": unit,
			"unit_class":          unitClass,
		},
		"stats": stats,
	}, nil)
	if err == nil {
		m.log().Info("statistics saved", "id", id, "hours", len(stats))
	}
	return err
}

func (c *HAClient) hasStatistic(ctx context.Context, id string) (bool, error) {
	var statistics []struct {
		ID string `json:"statistic_id"`
	}
	err := c.call(ctx, map[string]any{"type": "recorder/list_statistic_ids", "statistic_type": "sum"}, &statistics)
	if err != nil {
		return false, err
	}
	for _, s := range statistics {
		if s.ID == id {
			return true, nil
		}
	}
	return false, nil
}

type lastStatistic struct {
	Start time.Time // start of the last day with data
	Sum   float64
}

// findLastStatistic returns the last day with data over the past year, or nil.
func (c *HAClient) findLastStatistic(ctx context.Context, id string, now time.Time) (*lastStatistic, error) {
	today := startOfDay(now)
	for week := 0; week < 52; week++ {
		var result map[string][]struct {
			Start float64 `json:"start"` // in milliseconds
			Sum   float64 `json:"sum"`
		}
		err := c.call(ctx, map[string]any{
			"type":          "recorder/statistics_during_period",
			"start_time":    today.AddDate(0, 0, -7*(week+1)).Format(time.RFC3339),
			"end_time":      today.AddDate(0, 0, -7*week).Format(time.RFC3339),
			"statistic_ids": []string{id},
			"period":        "day",
		}, &result)
		if err != nil {
			return nil, err
		}
		if days := result[id]; len(days) > 0 {
			last := days[len(days)-1]
			start := time.UnixMilli(int64(last.Start))
			slog.Debug("last statistic found", "id", id, "day", isoDate(start))
			return &lastStatistic{Start: start, Sum: last.Sum}, nil
		}
	}
	return nil, nil
}

func (c *HAClient) clearStatistics(ctx context.Context, ids ...string) error {
	return c.call(ctx, map[string]any{"type": "recorder/clear_statistics", "statistic_ids": ids}, nil)
}

// entityPrices returns the numeric states of an entity between two dates.
func (c *HAClient) entityPrices(ctx context.Context, entityID string, from, to time.Time) ([]EntityPrice, error) {
	var history map[string][]struct {
		State       string  `json:"s"`
		LastUpdated float64 `json:"lu"` // in seconds
	}
	err := c.call(ctx, map[string]any{
		"type":             "history/history_during_period",
		"start_time":       from.UTC().Format(time.RFC3339),
		"end_time":         to.UTC().Format(time.RFC3339),
		"entity_ids":       []string{entityID},
		"minimal_response": true,
		"no_attributes":    true,
	}, &history)
	if err != nil || len(history[entityID]) == 0 {
		return nil, err
	}

	var states []struct {
		EntityID   string `json:"entity_id"`
		Attributes struct {
			Unit string `json:"unit_of_measurement"`
		} `json:"attributes"`
	}
	if err := c.call(ctx, map[string]any{"type": "get_states"}, &states); err != nil {
		return nil, err
	}
	unit := ""
	for _, s := range states {
		if s.EntityID == entityID {
			unit = s.Attributes.Unit
		}
	}

	var prices []EntityPrice
	for _, s := range history[entityID] {
		value, err := strconv.ParseFloat(s.State, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			continue // "unavailable", "unknown"...
		}
		prices = append(prices, EntityPrice{Time: time.UnixMilli(int64(s.LastUpdated * 1000)), Value: value, Unit: unit})
	}
	return prices, nil
}

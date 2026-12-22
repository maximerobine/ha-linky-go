package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const haToken = "ha-token"

// fakeHA implements the parts of Home Assistant's websocket API that are used,
// with an in-memory statistics store.
type fakeHA struct {
	*httptest.Server
	mu      sync.Mutex
	stats   map[string][]Statistic
	meta    map[string]map[string]any
	history map[string]string // entity ID to raw JSON states
	units   map[string]string
}

func newFakeHA(t *testing.T) *fakeHA {
	ha := &fakeHA{
		stats: map[string][]Statistic{}, meta: map[string]map[string]any{},
		history: map[string]string{}, units: map[string]string{},
	}
	ha.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(-1)
		ctx := r.Context()

		wsjson.Write(ctx, conn, map[string]any{"type": "auth_required", "ha_version": "2026.12.0"})
		var auth map[string]string
		if wsjson.Read(ctx, conn, &auth) != nil {
			return
		}
		if auth["type"] != "auth" || auth["access_token"] != haToken {
			wsjson.Write(ctx, conn, map[string]any{"type": "auth_invalid", "message": "Invalid access token or password"})
			return
		}
		wsjson.Write(ctx, conn, map[string]any{"type": "auth_ok", "ha_version": "2026.12.0"})

		lastID := 0
		for {
			var msg haRequest
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			response := map[string]any{"id": msg.ID, "type": "result", "success": true}
			if msg.ID <= lastID {
				response["success"] = false
				response["error"] = map[string]string{"code": "id_reuse", "message": "Identifier values have to increase."}
			} else if result, ok := ha.handle(msg); ok {
				response["result"] = result
			} else {
				response["success"] = false
				response["error"] = map[string]string{"code": "unknown_command", "message": "Unknown command."}
			}
			lastID = msg.ID
			wsjson.Write(ctx, conn, response)
		}
	}))
	t.Cleanup(ha.Close)
	return ha
}

type haRequest struct {
	ID           int            `json:"id"`
	Type         string         `json:"type"`
	Metadata     map[string]any `json:"metadata"`
	Stats        []Statistic    `json:"stats"`
	StatisticIDs []string       `json:"statistic_ids"`
	EntityIDs    []string       `json:"entity_ids"`
	StartTime    time.Time      `json:"start_time"`
	EndTime      time.Time      `json:"end_time"`
}

func (ha *fakeHA) handle(msg haRequest) (any, bool) {
	ha.mu.Lock()
	defer ha.mu.Unlock()

	switch msg.Type {
	case "recorder/list_statistic_ids":
		ids := []map[string]any{{"statistic_id": "sensor.other"}}
		for id := range ha.stats {
			ids = append(ids, map[string]any{"statistic_id": id})
		}
		return ids, true
	case "recorder/import_statistics":
		id := msg.Metadata["statistic_id"].(string)
		ha.meta[id] = msg.Metadata
		ha.stats[id] = append(ha.stats[id], msg.Stats...)
		return nil, true
	case "recorder/clear_statistics":
		for _, id := range msg.StatisticIDs {
			delete(ha.stats, id)
		}
		return nil, true
	case "recorder/statistics_during_period":
		result := map[string]any{}
		for _, id := range msg.StatisticIDs {
			var rows []map[string]any
			for _, s := range ha.stats[id] {
				start, _ := time.Parse(time.RFC3339, s.Start)
				if !start.Before(msg.StartTime) && start.Before(msg.EndTime) {
					rows = append(rows, map[string]any{
						"start": start.UnixMilli(), "end": start.Add(24 * time.Hour).UnixMilli(),
						"state": s.State, "sum": s.Sum, "change": s.State,
					})
				}
			}
			if rows != nil {
				result[id] = rows
			}
		}
		return result, true
	case "history/history_during_period":
		result := map[string]any{}
		for _, id := range msg.EntityIDs {
			if raw, ok := ha.history[id]; ok {
				result[id] = json.RawMessage(raw)
			}
		}
		return result, true
	case "get_states":
		states := []map[string]any{{"entity_id": "sun.sun", "state": "above_horizon", "attributes": map[string]any{}}}
		for id, unit := range ha.units {
			states = append(states, map[string]any{"entity_id": id, "state": "1", "attributes": map[string]any{"unit_of_measurement": unit}})
		}
		return states, true
	}
	return nil, false
}

func (ha *fakeHA) wsURL() string { return "ws" + strings.TrimPrefix(ha.URL, "http") }

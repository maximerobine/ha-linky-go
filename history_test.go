package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCSV(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReadHistory(t *testing.T) {
	// BOM, comma decimals, missing measures and incomplete rows
	dir := writeCSV(t, "historique_conso_123_2024.csv", "\ufeffdebut;fin;kW\r\n"+
		"2024-01-01T00:00:00+01:00;2024-01-01T00:30:00+01:00;0,512\r\n"+
		"2024-01-01T00:30:00+01:00;2024-01-01T01:00:00+01:00;1.5\r\n"+
		"2024-01-01T01:00:00+01:00;2024-01-01T01:30:00+01:00;null\r\n"+
		"2024-01-01T01:30:00+01:00;2024-01-01T02:00:00+01:00;\r\n")

	got, err := readHistory(dir, "123", false)
	if err != nil {
		t.Fatal(err)
	}
	assertPoints(t, got, []DataPoint{
		at(t, "2024-01-01T00:00:00+01:00", 512),
		at(t, "2024-01-01T00:30:00+01:00", 1500),
		at(t, "2024-01-01T01:00:00+01:00", 0),
	})
}

func TestReadHistoryIgnoresOtherMeters(t *testing.T) {
	dir := writeCSV(t, "historique_conso_123.csv", "debut;kW\n2024-01-01;1\n")
	for _, tt := range []struct {
		dir, prm   string
		production bool
	}{
		{dir, "12", false},
		{dir, "123", true},
		{filepath.Join(dir, "missing"), "123", false},
	} {
		got, err := readHistory(tt.dir, tt.prm, tt.production)
		if err != nil || len(got) != 0 {
			t.Errorf("%+v: got %v, %v, want nothing", tt, got, err)
		}
	}
}

func TestReadHistoryRejectsUnreadableFiles(t *testing.T) {
	for name, content := range map[string]string{
		"value":   "debut;kW\n2024-01-01;abc\n",
		"date":    "debut;kW\nyesterday;1\n",
		"columns": "date,value\n2024-01-01,1\n",
	} {
		dir := writeCSV(t, "historique_prod_123.csv", content)
		if _, err := readHistory(dir, "123", true); err == nil {
			t.Errorf("bad %s: want an error", name)
		}
	}
}

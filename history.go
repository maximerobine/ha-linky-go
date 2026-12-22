package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var historyFile = regexp.MustCompile(`historique_(conso|prod)_(\d+).*\.csv$`)

// readHistory looks for an Enedis export of the meter in dir and returns its
// points, or nothing if there is no such file.
func readHistory(dir, prm string, production bool) ([]DataPoint, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		slog.Debug("no CSV folder", "dir", dir)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		match := historyFile.FindStringSubmatch(entry.Name())
		if match != nil && match[2] == prm && (match[1] == "prod") == production {
			path := filepath.Join(dir, entry.Name())
			points, err := readHistoryFile(path)
			if err != nil {
				return nil, fmt.Errorf("cannot import %s: %w", path, err)
			}
			return points, nil
		}
	}
	slog.Debug("no CSV file for this meter", "prm", prm, "dir", dir)
	return nil, nil
}

func readHistoryFile(path string) ([]DataPoint, error) {
	slog.Info("importing CSV file", "file", path)
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	buffered := bufio.NewReader(file)
	if bom, _ := buffered.Peek(3); string(bom) == "\ufeff" {
		buffered.Discard(3)
	}
	reader := csv.NewReader(buffered)
	reader.Comma = ';'
	reader.ReuseRecord = true

	header, err := reader.Read()
	if err != nil {
		return nil, err
	}
	dateColumn, powerColumn := slices.Index(header, "debut"), slices.Index(header, "kW")
	if dateColumn < 0 || powerColumn < 0 {
		return nil, fmt.Errorf("columns 'debut' and 'kW' are required, found %q", header)
	}

	var points []DataPoint
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		date, power := record[dateColumn], record[powerColumn]
		if date == "" || power == "" {
			continue
		}
		start, err := parseTime(date)
		if err != nil {
			return nil, err
		}
		kW := 0.0
		if power != "null" {
			if kW, err = strconv.ParseFloat(strings.Replace(power, ",", ".", 1), 64); err != nil {
				return nil, err
			}
		}
		points = append(points, DataPoint{Time: start, Value: kW * 1000})
	}

	if len(points) > 0 {
		slog.Info("CSV file read", "points", len(points),
			"from", isoDate(points[0].Time), "to", isoDate(points[len(points)-1].Time))
	}
	return points, nil
}

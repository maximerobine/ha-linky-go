package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	version = "0.1.0"

	consoAPI = "https://conso.boris.sh"

	loadCurveDays = 7   // the load curve is only available for a week at a time
	dailyDays     = 179 // two requests of daily data complete the year
	dailyRequests = 2
)

// LinkyClient reads the data of one meter from Conso API.
type LinkyClient struct {
	baseURL    string
	token      string
	prm        string
	production bool
	http       *http.Client
	now        func() time.Time
}

func newLinkyClient(baseURL, token, prm string, production bool) (*LinkyClient, error) {
	prms, err := tokenPRMs(token)
	if err != nil {
		return nil, fmt.Errorf("invalid Conso API token for PRM %s: %w", prm, err)
	}
	if !slices.Contains(prms, prm) {
		return nil, fmt.Errorf("this Conso API token does not give access to PRM %s", prm)
	}
	return &LinkyClient{
		baseURL: baseURL, token: token, prm: prm, production: production,
		http: &http.Client{Timeout: 2 * time.Minute},
		now:  time.Now,
	}, nil
}

// tokenPRMs returns the meters a token gives access to. The signature can only
// be checked by the API.
func tokenPRMs(token string) ([]string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, err
	}
	var claims struct {
		Sub []string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, err
	}
	return claims.Sub, nil
}

type apiPoint struct {
	Value    *string `json:"v"`
	Date     string  `json:"d"`
	Interval string  `json:"p"`
}

type apiError struct {
	Status int
	Body   []byte
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Conso API returned an error (status %d): %s", e.Status, e.Body)
}

// isHistoryLimit tells if an error only means that there is no older data.
func isHistoryLimit(err error) bool {
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		return false
	}
	body := string(apiErr.Body)
	return strings.Contains(body, "The requested period cannot be anterior to the meter") ||
		strings.Contains(body, "The start date must be greater than the history deadline") ||
		strings.Contains(body, "no measure found for this usage point")
}

// energyData returns the points from firstDay until yesterday, oldest first,
// or up to a year of history if firstDay is zero. The last week is detailed,
// older data is daily. Failed requests are logged, and what could be retrieved
// is returned.
func (c *LinkyClient) energyData(ctx context.Context, firstDay time.Time) []DataPoint {
	kind, loadCurve, daily := "consumption", "courbe_de_charge_consommation", "consommation_quotidienne"
	if c.production {
		kind, loadCurve, daily = "production", "courbe_de_charge_production", "production_quotidienne"
	}
	today := startOfDay(c.now())

	// period returns the given number of days before to, limited to firstDay.
	period := func(to time.Time, days int) (from time.Time, limitReached bool) {
		from = to.AddDate(0, 0, -days)
		if !firstDay.IsZero() && !from.After(startOfDay(firstDay)) {
			return startOfDay(firstDay), true
		}
		return from, false
	}

	to := today
	from, limitReached := period(to, loadCurveDays)
	points, err := c.fetch(ctx, loadCurve, from, to)
	if err != nil {
		warnf("Cannot fetch %s load curve from %s to %s: %v", kind, isoDate(from), isoDate(to), err)
	} else {
		debugf("Successfully retrieved %s load curve from %s to %s", kind, isoDate(from), isoDate(to))
		to = from
	}

	for i := 0; i < dailyRequests && !limitReached; i++ {
		from, limitReached = period(to, dailyDays)
		older, err := c.fetch(ctx, daily, from, to)
		if err != nil {
			if firstDay.IsZero() && isHistoryLimit(err) {
				infof("All available %s data has been imported", kind)
			} else {
				warnf("Cannot fetch daily %s data from %s to %s: %v", kind, isoDate(from), isoDate(to), err)
			}
			break
		}
		debugf("Successfully retrieved daily %s data from %s to %s", kind, isoDate(from), isoDate(to))
		points = append(older, points...)
		to = from
	}

	if len(points) == 0 {
		warnf("Data import returned nothing !")
	} else {
		infof("Data import returned %d data points from %s to %s", len(points),
			points[0].Time.Format(dayMonthYear), points[len(points)-1].Time.Format(dayMonthYear))
	}
	return points
}

func isoDate(t time.Time) string { return t.Format(time.DateOnly) }

func (c *LinkyClient) fetch(ctx context.Context, endpoint string, from, to time.Time) ([]DataPoint, error) {
	query := url.Values{"dateDebut": {isoDate(from)}, "dateFin": {isoDate(to)}, "pointId": {c.prm}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/"+endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ha-linky-go/"+version)

	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, &apiError{Status: res.StatusCode, Body: body}
	}

	var data struct {
		Grandeur []struct {
			Points []apiPoint `json:"points"`
		} `json:"grandeur"`
	}
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("unexpected response from Conso API: %w", err)
	}

	isLoadCurve := strings.HasPrefix(endpoint, "courbe_de_charge")
	var points []DataPoint
	for _, g := range data.Grandeur {
		for _, p := range g.Points {
			point, err := p.parse(isLoadCurve)
			if err != nil {
				return nil, fmt.Errorf("unexpected response from Conso API: %w", err)
			}
			points = append(points, point)
		}
	}
	return points, nil
}

// parse converts a point of the API. Load curve points are dated at the end of
// their interval.
func (p apiPoint) parse(isLoadCurve bool) (DataPoint, error) {
	date, err := parseTime(p.Date)
	if err != nil {
		return DataPoint{}, err
	}
	if isLoadCurve {
		date = date.Add(-parseInterval(p.Interval))
	}
	var value float64
	if p.Value != nil && *p.Value != "" {
		if value, err = strconv.ParseFloat(*p.Value, 64); err != nil {
			return DataPoint{}, err
		}
	}
	return DataPoint{Time: date, Value: value}, nil
}

var (
	intervalParts = regexp.MustCompile(`(\d+)([DHM])`)
	units         = map[string]time.Duration{"D": 24 * time.Hour, "H": time.Hour, "M": time.Minute}
)

// parseInterval reads an ISO 8601 duration such as PT30M, or plain minutes.
func parseInterval(s string) time.Duration {
	var total time.Duration
	for _, part := range intervalParts.FindAllStringSubmatch(strings.ToUpper(s), -1) {
		n, _ := strconv.Atoi(part[1])
		total += time.Duration(n) * units[part[2]]
	}
	if total > 0 {
		return total
	}
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Minute
	}
	return time.Minute
}

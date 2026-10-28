// Package weather asks Open-Meteo (free, no key) for the daily rain forecast. It is the service's
// only call outside this computer, and it is off unless enabled (ATLAS_WEATHER=1): without it,
// rain comes from what the traveller says.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type DayForecast struct {
	Date       string  `json:"date"`
	RainChance int     `json:"rain_chance"` // %
	RainMM     float64 `json:"rain_mm"`
	Rainy      bool    `json:"rainy"`
	TempMax    float64 `json:"temp_max"`
}

type Client struct {
	Base string // https://api.open-meteo.com
	HTTP *http.Client
}

func New() *Client {
	return &Client{Base: "https://api.open-meteo.com", HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Rainy is the rule for "move outdoor places": a 60% chance of rain, or 2 mm expected.
func Rainy(chance int, mm float64) bool { return chance >= 60 || mm >= 2 }

func (c *Client) Forecast(ctx context.Context, lat, lon float64, tz, from, to string) ([]DayForecast, error) {
	q := url.Values{}
	q.Set("latitude", fmt.Sprintf("%.4f", lat))
	q.Set("longitude", fmt.Sprintf("%.4f", lon))
	q.Set("daily", "precipitation_probability_max,precipitation_sum,temperature_2m_max")
	q.Set("timezone", tz)
	q.Set("start_date", from)
	q.Set("end_date", to)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/v1/forecast?"+q.Encode(), nil)
	req.Header.Set("User-Agent", "Atlas/0.1 (https://github.com/YUStulinu/Atlas)")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Open-Meteo answered %s (forecasts reach about 16 days ahead)", resp.Status)
	}
	var r struct {
		Daily struct {
			Time   []string   `json:"time"`
			Chance []*int     `json:"precipitation_probability_max"`
			Sum    []*float64 `json:"precipitation_sum"`
			Temp   []*float64 `json:"temperature_2m_max"`
		} `json:"daily"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	var out []DayForecast
	for i, d := range r.Daily.Time {
		f := DayForecast{Date: d}
		if i < len(r.Daily.Chance) && r.Daily.Chance[i] != nil {
			f.RainChance = *r.Daily.Chance[i]
		}
		if i < len(r.Daily.Sum) && r.Daily.Sum[i] != nil {
			f.RainMM = *r.Daily.Sum[i]
		}
		if i < len(r.Daily.Temp) && r.Daily.Temp[i] != nil {
			f.TempMax = *r.Daily.Temp[i]
		}
		f.Rainy = Rainy(f.RainChance, f.RainMM)
		out = append(out, f)
	}
	return out, nil
}

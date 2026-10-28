package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestForecast(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("daily") == "" || r.URL.Query().Get("timezone") != "Europe/Rome" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"daily":{"time":["2026-11-03","2026-11-04","2026-11-05"],
			"precipitation_probability_max":[80,10,null],"precipitation_sum":[5.2,0,3.1],"temperature_2m_max":[14,17,null]}}`))
	}))
	defer srv.Close()
	c := New()
	c.Base = srv.URL
	f, err := c.Forecast(context.Background(), 41.9, 12.5, "Europe/Rome", "2026-11-03", "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	if len(f) != 3 || !f[0].Rainy || f[1].Rainy || !f[2].Rainy || f[2].RainChance != 0 {
		t.Fatalf("%+v", f)
	}
}

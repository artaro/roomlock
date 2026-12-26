// Package telemetrytest reads metrics in tests, as Prometheus would see them.
package telemetrytest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Samples maps each series, written as in the page ('name{label="value"}'), to
// its value.
type Samples map[string]float64

// Scrape reads every series of reg.
func Scrape(t testing.TB, reg *prometheus.Registry) Samples {
	t.Helper()
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: %d %s", rec.Code, rec.Body)
	}
	return Parse(t, rec.Body)
}

// Parse reads a page in the Prometheus text format.
func Parse(t testing.TB, page io.Reader) Samples {
	t.Helper()
	body, err := io.ReadAll(page)
	if err != nil {
		t.Fatal(err)
	}
	samples := Samples{}
	for line := range strings.Lines(string(body)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		cut := strings.LastIndexByte(line, ' ')
		value, err := strconv.ParseFloat(line[cut+1:], 64)
		if err != nil {
			t.Fatalf("metrics line %q: %v", line, err)
		}
		samples[line[:cut]] = value
	}
	return samples
}

// Want checks the value of each given series; one that is missing fails too.
func (s Samples) Want(t testing.TB, want Samples) {
	t.Helper()
	for series, value := range want {
		if got, ok := s[series]; !ok || got != value {
			t.Errorf("%s = %v (present: %v), want %v", series, got, ok, value)
		}
	}
}

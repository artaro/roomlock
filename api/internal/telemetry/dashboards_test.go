package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace/noop"
)

type emptyOutbox struct{}

func (emptyOutbox) QueryRow(context.Context, string, ...any) pgx.Row { return emptyOutbox{} }

func (emptyOutbox) Scan(...any) error { return nil }

// everyMetric returns the names of all series that the API and the worker report.
func everyMetric(t *testing.T) map[string]bool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://localhost:1/none") // never connects
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	reg := prometheus.NewRegistry()
	RegisterPool(reg, pool)
	RegisterOutbox(reg, emptyOutbox{}, quietLogger())
	names := map[string]bool{"roomlock_job_last_success_timestamp_seconds": true} // needs Postgres: TestMetrics_R16_JobRuns
	CacheLookups(reg)
	ConsumerEvents(reg, "email")
	TaskSuccess(reg)
	router := chi.NewRouter()
	router.Use(HTTPRequests(reg, noop.NewTracerProvider()))
	router.Get("/hotels", func(http.ResponseWriter, *http.Request) {})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/hotels", nil))

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetMetric()[0].GetHistogram() == nil {
			names[f.GetName()] = true
			continue
		}
		for _, suffix := range []string{"_bucket", "_count", "_sum"} {
			names[f.GetName()+suffix] = true
		}
	}
	return names
}

// Spec 014 R16: a renamed metric or recorded rule would leave a panel empty and an
// alert silent, without any error.
func TestDashboards_R16_KnownMetrics(t *testing.T) {
	const dir = "../../../deploy/base/monitoring/"
	rules, err := os.ReadFile(dir + "rules.yaml")
	if err != nil {
		t.Fatal(err)
	}
	known := everyMetric(t)
	for _, m := range regexp.MustCompile(`record: (\S+)`).FindAllSubmatch(rules, -1) {
		known[string(m[1])] = true
	}
	production, err := os.ReadFile("../../../deploy/overlays/production/monitoring/rules-production.yaml") // spec 017 R16
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"rules.yaml": rules, "rules-production.yaml": production}
	dashboards, err := filepath.Glob(dir + "dashboards/*.json")
	if err != nil || len(dashboards) != 3 {
		t.Fatalf("found dashboards %v (err %v), want 3", dashboards, err)
	}
	for _, path := range dashboards {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(data) {
			t.Errorf("%s isn't valid JSON", path)
		}
		files[filepath.Base(path)] = data
	}
	name := regexp.MustCompile(`\broomlock[_:][\w:]+`)
	used := 0
	for file, data := range files {
		for _, found := range name.FindAllString(string(data), -1) {
			used++
			if !known[found] {
				t.Errorf("%s uses %s, which nothing reports", file, found)
			}
		}
	}
	if used == 0 {
		t.Error("found no metric names")
	}
}

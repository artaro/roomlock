package main

import (
	"context"
	"net/http"
	"testing"
)

// Spec 015 R3: a visitor gets a variant of every running experiment and of no
// stopped one, sorted by the key's bytes, and nothing is written. The answer
// lists every experiment, so this test has its own database.
func TestAssignments_R3_RunningExperimentsOnly(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	api := runAPI(t, databaseURL, "", "")
	v := &visitor{t: t, api: api, header: http.Header{"X-Visitor-Id": {"7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"}}}
	check := func(want string) {
		t.Helper()
		if code, answer := v.send(http.MethodGet, "/experiments/assignments", ""); code != http.StatusOK || answer != want+"\n" {
			t.Errorf("%d %s, want 200 %s", code, answer, want)
		}
	}
	check(`{"data":[]}`)

	// By its bytes "photo-size" comes before "photos"; by many languages' rules
	// it comes after. The buckets of section 6.2: price-display 80, photo-size 5.
	if _, err := conn.Exec(context.Background(), `
		INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                         planned_control, planned_treatment, started_at, stopped_at)
		SELECT key, 'd', percent, 1000, 200, 1, 1, '2026-12-01', stopped_at::timestamptz
		FROM (VALUES ('price-display', 80, NULL), ('photos', 90, '2026-12-02'), ('photo-size', 10, NULL)) v (key, percent, stopped_at)`); err != nil {
		t.Fatal(err)
	}
	check(`{"data":[{"experimentKey":"photo-size","variant":"treatment"},{"experimentKey":"price-display","variant":"control"}]}`)
	if _, err := conn.Exec(context.Background(), `UPDATE experiments SET stopped_at = NULL WHERE key = 'photos'`); err != nil {
		t.Fatal(err)
	}
	code, answer := v.send(http.MethodGet, "/experiments/assignments", "")
	if want := `{"data":[{"experimentKey":"photo-size",`; code != http.StatusOK || len(answer) < len(want) || answer[:len(want)] != want {
		t.Errorf("%d %s, want photo-size before photos", code, answer)
	}

	var rows int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM experiment_exposures`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("asking for variants recorded %d exposures", rows)
	}
}

// Spec 016 R6: the real API has the limit. Here nothing is stored, because the
// experiment is unknown, and those requests count too.
func TestAPI_R6_LimitsExposures(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	v := &visitor{t: t, api: runAPI(t, databaseURL, "", ""), header: http.Header{"X-Visitor-Id": {"7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"}}}
	for i := range 21 {
		want := http.StatusNotFound
		if i == 20 {
			want = http.StatusTooManyRequests
		}
		if code, answer := v.send(http.MethodPost, "/experiments/unknown/exposures", ""); code != want {
			t.Fatalf("exposure %d: %d %s, want %d", i+1, code, answer, want)
		}
	}
}

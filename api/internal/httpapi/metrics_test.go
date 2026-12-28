package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/telemetry"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

// moodyHotels panics for the city "Panic" and answers "Slow" only once the
// caller has left.
type moodyHotels struct {
	fakeSearcher
	entered chan struct{}
}

func (h *moodyHotels) Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error) {
	switch p.City {
	case "Panic":
		panic("boom")
	case "Slow":
		close(h.entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, nil
}

func measuredRouter() (http.Handler, *moodyHotels, *prometheus.Registry) {
	reg, hotels := prometheus.NewRegistry(), &moodyHotels{entered: make(chan struct{})}
	return NewRouter(Deps{
		Logger:    quietLogger(),
		DB:        fakePinger{},
		Hotels:    hotels,
		Now:       func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
		Telemetry: telemetry.HTTPRequests(reg, sdktrace.NewTracerProvider()),
	}), hotels, reg
}

const (
	requestCount = "roomlock_http_request_duration_seconds_count"
	searchPath   = "/hotels?checkIn=2027-01-10&checkOut=2027-01-12&guests=2&city="
)

// requestCounts returns the number of requests of each series.
func requestCounts(t *testing.T, reg *prometheus.Registry) telemetrytest.Samples {
	t.Helper()
	counts := telemetrytest.Samples{}
	for series, n := range telemetrytest.Scrape(t, reg) {
		if strings.HasPrefix(series, requestCount) {
			counts[strings.TrimPrefix(series, requestCount)] = n
		}
	}
	return counts
}

// Spec 014 R2: every finished request counts once, under its method, route and
// code; health checks don't count.
func TestHTTPMetrics_R2_CountsEachRequestOnce(t *testing.T) {
	for _, c := range []struct {
		name, method, path string
		status             int
		want               string // "" means not counted
	}{
		{"found", "GET", searchPath + "Bangkok", 200, `{code="200",method="GET",route="/hotels"}`},
		{"bad input", "GET", "/hotels", 400, `{code="400",method="GET",route="/hotels"}`},
		{"a pattern, not the path", "GET", "/hotels/7", 200, `{code="200",method="GET",route="/hotels/{id}"}`},
		{"unknown path", "GET", "/nope", 404, `{code="404",method="GET",route="unmatched"}`},
		{"unknown path in a group", "GET", "/auth/nope", 404, `{code="404",method="GET",route="unmatched"}`},
		{"wrong method", "DELETE", "/hotels", 405, `{code="405",method="other",route="unmatched"}`},
		{"no such method", "BREW", "/hotels", 405, `{code="405",method="other",route="unmatched"}`},
		{"refused before its route", "GET", "/holds/7", 401, `{code="401",method="GET",route="/holds/{id}"}`},
		{"group root", "POST", "/bookings", 401, `{code="401",method="POST",route="/bookings"}`},
		{"unknown path, refused", "GET", "/holds/7/nope", 401, `{code="401",method="GET",route="unmatched"}`},
		{"panic", "GET", searchPath + "Panic", 500, `{code="500",method="GET",route="/hotels"}`},
		{"liveness", "GET", "/healthz", 200, ""},
		{"readiness", "GET", "/readyz", 200, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _, reg := measuredRouter()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d", rec.Code, c.status)
			}
			got := requestCounts(t, reg)
			want := telemetrytest.Samples{}
			if c.want != "" {
				want[c.want] = 1
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("counted %v, want %v", got, want)
			}
		})
	}

	t.Run("caller gone", func(t *testing.T) {
		h, hotels, reg := measuredRouter()
		srv := httptest.NewServer(h)
		defer srv.Close()
		ctx, leave := context.WithCancel(context.Background())
		go func() {
			<-hotels.entered
			leave()
		}()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+searchPath+"Slow", nil)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
			t.Fatal("the request was answered, want it cancelled")
		}
		srv.Close() // waits for the handler
		want := telemetrytest.Samples{`{code="499",method="GET",route="/hotels"}`: 1}
		if got := requestCounts(t, reg); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("counted %v, want %v", got, want)
		}
	})
}

// Spec 014 R3: 1,000 requests with different unknown paths, hotel IDs and
// methods make no more series than one request of each kind.
func TestHTTPMetrics_R3_SeriesStayBounded(t *testing.T) {
	send := func(n int) int {
		h, _, reg := measuredRouter()
		for i := range n {
			for _, r := range [][2]string{
				{"GET", fmt.Sprintf("/nope-%d/%d", i, i)},
				{"GET", fmt.Sprintf("/hotels/%d", i+1)},
				{fmt.Sprintf("M%d", i), "/hotels"},
				{"GET", fmt.Sprintf("/holds/%d/x%d", i, i)},
			} {
				h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(r[0], r[1], nil))
			}
		}
		return len(telemetrytest.Scrape(t, reg))
	}
	one, many := send(1), send(250)
	if one == 0 || many != one {
		t.Errorf("%d series after 1,000 requests, %d after one of each kind", many, one)
	}
}

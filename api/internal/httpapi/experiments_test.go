package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/experiment"
)

const testVisitor = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"

// fakeExperiments is an ExperimentService that returns canned answers.
type fakeExperiments struct {
	assignments []experiment.Assignment
	list        []experiment.Experiment
	one         experiment.Experiment
	result      experiment.Result
	err         error
}

func (f *fakeExperiments) Assignments(context.Context, string) ([]experiment.Assignment, error) {
	return f.assignments, f.err
}
func (f *fakeExperiments) Expose(context.Context, string, string, time.Time) error { return f.err }
func (f *fakeExperiments) Create(context.Context, experiment.CreateInput, time.Time) (experiment.Experiment, error) {
	return f.one, f.err
}
func (f *fakeExperiments) List(context.Context) ([]experiment.Experiment, error) {
	return f.list, f.err
}
func (f *fakeExperiments) Stop(context.Context, string, time.Time) (experiment.Experiment, error) {
	return f.one, f.err
}
func (f *fakeExperiments) Results(context.Context, string, time.Time) (experiment.Result, error) {
	return f.result, f.err
}

// experimentRouter is a router with a fake guest and a fake admin session.
func experimentRouter(t *testing.T, svc ExperimentService) (h http.Handler, guest, admin string) {
	t.Helper()
	accounts := newFakeAuth()
	accounts.addUser("guest@example.com", "validpassword12", "guest")
	accounts.addUser("admin@example.com", "validpassword12", "admin")
	return NewRouter(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: fakePinger{}, Hotels: &fakeSearcher{},
		Now: func() time.Time { return authNow }, Auth: accounts, Experiments: svc,
	}), accounts.addSession(t, "guest@example.com"), accounts.addSession(t, "admin@example.com")
}

// visitorHeader is one X-Visitor-Id header per value.
func visitorHeader(ids ...string) http.Header { return http.Header{"X-Visitor-Id": ids} }

func expose(key string, ids ...string) req {
	return req{method: "POST", path: "/experiments/" + key + "/exposures", header: visitorHeader(ids...)}
}

func assignments(ids ...string) req {
	return req{method: "GET", path: "/experiments/assignments", header: visitorHeader(ids...)}
}

func postExperiment(token, body string) req {
	q := authed("POST", "/admin/experiments", token)
	q.body = body
	return q
}

// An unequal split, so that a test notices a wrong percentage or swapped
// variants.
const experimentBody = `{"key":"price-display","description":"Total first","treatmentPercent":10,"baselineBps":1000,"minimumEffectBps":200}`

// experimentContractCases produce every documented status of the spec 015
// endpoints.
func experimentContractCases(t *testing.T) []contractCase {
	t.Helper()
	stopped := authNow.Add(time.Hour)
	running := experiment.Experiment{
		CreateInput: experiment.CreateInput{Key: "price-display", Description: "Total first", TreatmentPercent: 50, BaselineBps: 1000, MinimumEffectBps: 200},
		Planned:     experiment.Counts{Control: 3841, Treatment: 3841}, StartedAt: authNow,
	}
	simulated := running
	simulated.Key, simulated.StoppedAt = "sim-price-display", &stopped

	const (
		assignmentsPath = "/experiments/assignments"
		exposures       = "/experiments/{key}/exposures"
		admin           = "/admin/experiments"
		stop            = "/admin/experiments/{key}/stop"
		stopURL         = "/admin/experiments/price-display/stop"
		results         = "/admin/experiments/{key}/results"
		resultsURL      = "/admin/experiments/price-display/results"
	)
	// One with every value, and one with every null.
	sample, booked := experiment.Counts{Control: 3841, Treatment: 3841}, experiment.Counts{Control: 262, Treatment: 353}
	verdict, test := experiment.Judge(50, sample, sample, booked)
	full := experiment.Result{
		Experiment: running, Verdict: verdict, Visitors: sample, Booked: 615,
		ResultAt: &stopped, SplitPValue: experiment.SplitPValue(sample, 50), Test: test,
	}
	nobody := experiment.ZTest(sample, experiment.Counts{})
	noInterval := full
	noInterval.Test = &nobody
	h, guest, token := experimentRouter(t, &fakeExperiments{
		assignments: []experiment.Assignment{{Key: "photo-size", Variant: "treatment"}, {Key: "price-display", Variant: "control"}},
		list:        []experiment.Experiment{simulated, running}, one: running, result: full,
	})
	hEmpty, _, tokenEmpty := experimentRouter(t, &fakeExperiments{one: simulated, result: experiment.Result{Experiment: simulated, Verdict: experiment.StoppedEarly}})
	hNobody, _, tokenNobody := experimentRouter(t, &fakeExperiments{result: noInterval})
	cases := []contractCase{
		{"assignments: two", assignmentsPath, h, assignments(testVisitor), 200},
		{"assignments: none", assignmentsPath, hEmpty, assignments(testVisitor), 200},
		{"assignments: no visitor", assignmentsPath, h, assignments(), 400},
		{"exposure: recorded", exposures, h, expose("price-display", testVisitor), 204},
		{"exposure: bad key", exposures, h, expose("Price", testVisitor), 400},
		{"create: ok", admin, h, postExperiment(token, experimentBody), 201},
		{"create: bad body", admin, h, postExperiment(token, `{}`), 400},
		{"create: no cookie", admin, h, postExperiment("", experimentBody), 401},
		{"create: guest", admin, h, postExperiment(guest, experimentBody), 403},
		{"experiments: two", admin, h, authed("GET", admin, token), 200},
		{"experiments: none", admin, hEmpty, authed("GET", admin, tokenEmpty), 200},
		{"experiments: no cookie", admin, h, authed("GET", admin, ""), 401},
		{"experiments: guest", admin, h, authed("GET", admin, guest), 403},
		{"stop: ok", stop, hEmpty, authed("POST", stopURL, tokenEmpty), 200},
		{"stop: bad key", stop, h, authed("POST", "/admin/experiments/ab/stop", token), 400},
		{"stop: no cookie", stop, h, authed("POST", stopURL, ""), 401},
		{"stop: guest", stop, h, authed("POST", stopURL, guest), 403},
		{"results: a verdict", results, h, authed("GET", resultsURL, token), 200},
		{"results: nothing to show", results, hEmpty, authed("GET", resultsURL, tokenEmpty), 200},
		{"results: nobody booked", results, hNobody, authed("GET", resultsURL, tokenNobody), 200},
		{"results: bad key", results, h, authed("GET", "/admin/experiments/ab/results", token), 400},
		{"results: no cookie", results, h, authed("GET", resultsURL, ""), 401},
		{"results: guest", results, h, authed("GET", resultsURL, guest), 403},
	}
	failing := func(err error) (http.Handler, string) {
		h, _, admin := experimentRouter(t, &fakeExperiments{err: err})
		return h, admin
	}
	h, token = failing(experiment.ErrNotFound)
	cases = append(cases,
		contractCase{"exposure: unknown", exposures, h, expose("price-display", testVisitor), 404},
		contractCase{"stop: unknown", stop, h, authed("POST", stopURL, token), 404},
		contractCase{"results: unknown", results, h, authed("GET", resultsURL, token), 404})
	h, _ = failing(experiment.ErrStopped)
	cases = append(cases, contractCase{"exposure: stopped", exposures, h, expose("price-display", testVisitor), 409})
	h, token = failing(experiment.ErrKeyTaken)
	cases = append(cases, contractCase{"create: used key", admin, h, postExperiment(token, experimentBody), 409})
	h, token = failing(errDBDown)
	return append(cases,
		contractCase{"assignments: database error", assignmentsPath, h, assignments(testVisitor), 500},
		contractCase{"exposure: database error", exposures, h, expose("price-display", testVisitor), 500},
		contractCase{"create: database error", admin, h, postExperiment(token, experimentBody), 500},
		contractCase{"experiments: database error", admin, h, authed("GET", admin, token), 500},
		contractCase{"stop: database error", stop, h, authed("POST", stopURL, token), 500},
		contractCase{"results: database error", results, h, authed("GET", resultsURL, token), 500})
}

// Spec 015 section 6.3: the endpoints match the contract (0.10.0), never let
// an answer be cached, and the contract rejects drift in them.
func TestContract_R7_ExperimentEndpoints(t *testing.T) {
	c := loadContract(t)
	info, _ := c.doc["info"].(map[string]any)
	if info["version"] != "0.10.0" {
		t.Errorf("info.version = %v, want 0.10.0", info["version"])
	}
	for _, tc := range experimentContractCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			runContractCase(t, c, tc)
			if got := tc.q.do(tc.h).Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}
	const good = `"key":"price-display","description":"d","treatmentPercent":50,"baselineBps":1000,"minimumEffectBps":200,` +
		`"plannedVisitors":{"control":3841,"treatment":3841},"startedAt":"2027-01-01T00:00:00Z"`
	for _, tc := range []struct{ name, method, path, body string }{
		{"null list", "GET", "/admin/experiments", `{"data":null}`},
		{"null assignments", "GET", "/experiments/assignments", `{"data":null}`},
		{"unknown variant", "GET", "/experiments/assignments", `{"data":[{"experimentKey":"price-display","variant":"b"}]}`},
		{"visitor returned", "GET", "/experiments/assignments", `{"data":[{"experimentKey":"price-display","variant":"control","visitorId":"x"}]}`},
		{"simulated missing", "POST", "/admin/experiments/{key}/stop", `{"data":{` + good + `,"stoppedAt":null}}`},
		{"results with one variant's bookings", "GET", "/admin/experiments/{key}/results", `{"data":{"experiment":{` + good + `,"simulated":false,"stoppedAt":null},` +
			`"verdict":"collecting","visitors":{"control":1,"treatment":1},"booked":1,"bookedControl":1,"resultAt":null,"splitPValue":1,"test":null}}`},
		{"stoppedAt missing", "POST", "/admin/experiments/{key}/stop", `{"data":{` + good + `,"simulated":false}}`},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			_, _ = rec.WriteString(tc.body)
			if err := c.check(tc.path, tc.method, rec); err == nil {
				t.Fatal("the contract accepted it")
			}
		})
	}
}

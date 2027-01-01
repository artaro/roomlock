package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/artaro/roomlock/api/internal/experiment"
)

// ExperimentService is what the experiment handlers need (spec 015);
// *experiment.Repository implements it.
type ExperimentService interface {
	Assignments(ctx context.Context, visitorID string) ([]experiment.Assignment, error)
	Expose(ctx context.Context, key, visitorID string, now time.Time) error
	Create(ctx context.Context, in experiment.CreateInput, now time.Time) (experiment.Experiment, error)
	List(ctx context.Context) ([]experiment.Experiment, error)
	Stop(ctx context.Context, key string, now time.Time) (experiment.Experiment, error)
	Results(ctx context.Context, key string, now time.Time) (experiment.Result, error)
	Unlink(ctx context.Context, visitorID string) error
}

type assignmentJSON struct {
	ExperimentKey string `json:"experimentKey"`
	Variant       string `json:"variant"`
}

type variantCountsJSON struct {
	Control   int `json:"control"`
	Treatment int `json:"treatment"`
}

type experimentJSON struct {
	Key              string            `json:"key"`
	Description      string            `json:"description"`
	TreatmentPercent int               `json:"treatmentPercent"`
	BaselineBps      int               `json:"baselineBps"`
	MinimumEffectBps int               `json:"minimumEffectBps"`
	PlannedVisitors  variantCountsJSON `json:"plannedVisitors"`
	Simulated        bool              `json:"simulated"`
	StartedAt        string            `json:"startedAt"`
	StoppedAt        *string           `json:"stoppedAt"`
}

func toExperimentJSON(e experiment.Experiment) experimentJSON {
	return experimentJSON{
		Key: e.Key, Description: e.Description, TreatmentPercent: e.TreatmentPercent,
		BaselineBps: e.BaselineBps, MinimumEffectBps: e.MinimumEffectBps,
		PlannedVisitors: variantCountsJSON(e.Planned), Simulated: e.Simulated(),
		StartedAt: e.StartedAt.UTC().Format(time.RFC3339), StoppedAt: timestamp(e.StoppedAt),
	}
}

// writeExperimentError answers an error of an ExperimentService. action is
// the log line of an unexpected one.
func writeExperimentError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, action string, err error) {
	switch {
	case errors.Is(err, experiment.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", nil)
	case errors.Is(err, experiment.ErrStopped):
		writeError(w, http.StatusConflict, "experiment_stopped", nil)
	case errors.Is(err, experiment.ErrKeyTaken):
		writeError(w, http.StatusConflict, "conflict", &FieldError{Field: "key", Message: "this key was already used; an experiment needs a new one"})
	default:
		logger.ErrorContext(r.Context(), action, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", nil)
	}
}

// listAssignments is GET /experiments/assignments (R3).
func listAssignments(logger *slog.Logger, svc ExperimentService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visitorID, err := experiment.ParseVisitorID(r.Header.Values(experiment.VisitorIDHeader))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		assignments, err := svc.Assignments(r.Context(), visitorID)
		if err != nil {
			writeExperimentError(w, r, logger, "list assignments", err)
			return
		}
		out := make([]assignmentJSON, 0, len(assignments))
		for _, a := range assignments {
			out = append(out, assignmentJSON{ExperimentKey: a.Key, Variant: a.Variant})
		}
		writeJSON(w, http.StatusOK, dataBody{Data: out})
	}
}

// recordExposure is POST /experiments/{key}/exposures (R4). Any body is
// ignored.
func recordExposure(logger *slog.Logger, svc ExperimentService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visitorID, err := experiment.ParseVisitorID(r.Header.Values(experiment.VisitorIDHeader))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		key := chi.URLParam(r, "key")
		if err := experiment.ValidateKey(key); err != nil {
			writeValidationError(w, err)
			return
		}
		if err := svc.Expose(r.Context(), key, visitorID, now()); err != nil {
			writeExperimentError(w, r, logger, "record exposure", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// unlinkVisitor is DELETE /experiments/visitor (spec 017 R24). An unknown ID
// gets the same answer as a known one.
func unlinkVisitor(logger *slog.Logger, svc ExperimentService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visitorID, err := experiment.ParseVisitorID(r.Header.Values(experiment.VisitorIDHeader))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		if err := svc.Unlink(r.Context(), visitorID); err != nil {
			writeExperimentError(w, r, logger, "unlink visitor", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// createExperimentRequest uses pointers so a missing field or JSON null fails
// on its own field (section 6.3).
type createExperimentRequest struct {
	Key              *string  `json:"key"`
	Description      *string  `json:"description"`
	TreatmentPercent *float64 `json:"treatmentPercent"`
	BaselineBps      *float64 `json:"baselineBps"`
	MinimumEffectBps *float64 `json:"minimumEffectBps"`
}

// readCreateInput reads and checks the body that a create and a plan share.
// When it isn't valid, it answers 400 and returns false.
func readCreateInput(w http.ResponseWriter, r *http.Request) (experiment.CreateInput, bool) {
	var req createExperimentRequest
	if fe := decodeJSONObject(w, r, &req, "must be a JSON object with only key and description (strings), and treatmentPercent, baselineBps and minimumEffectBps (whole numbers)"); fe != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", fe)
		return experiment.CreateInput{}, false
	}
	in, err := experiment.ValidateCreate(req.Key, req.Description, req.TreatmentPercent, req.BaselineBps, req.MinimumEffectBps)
	if err != nil {
		writeValidationError(w, err)
		return experiment.CreateInput{}, false
	}
	return in, true
}

type planJSON struct {
	PlannedVisitors variantCountsJSON `json:"plannedVisitors"`
}

// planExperiment is POST /admin/experiments/plan (spec 016 R12): the plan that
// a create with this body would store. It reads and writes no experiment.
func planExperiment(w http.ResponseWriter, r *http.Request) {
	in, ok := readCreateInput(w, r)
	if !ok {
		return
	}
	plan := experiment.Plan(in.TreatmentPercent, in.BaselineBps, in.MinimumEffectBps)
	writeJSON(w, http.StatusOK, dataBody{Data: planJSON{PlannedVisitors: variantCountsJSON(plan)}})
}

// createExperiment is POST /admin/experiments (R7).
func createExperiment(logger *slog.Logger, svc ExperimentService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		in, ok := readCreateInput(w, r)
		if !ok {
			return
		}
		e, err := svc.Create(r.Context(), in, now())
		if err != nil {
			writeExperimentError(w, r, logger, "create experiment", err)
			return
		}
		writeJSON(w, http.StatusCreated, dataBody{Data: toExperimentJSON(e)})
	}
}

// listExperiments is GET /admin/experiments (R9).
func listExperiments(logger *slog.Logger, svc ExperimentService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		experiments, err := svc.List(r.Context())
		if err != nil {
			writeExperimentError(w, r, logger, "list experiments", err)
			return
		}
		out := make([]experimentJSON, 0, len(experiments))
		for _, e := range experiments {
			out = append(out, toExperimentJSON(e))
		}
		writeJSON(w, http.StatusOK, dataBody{Data: out})
	}
}

// stopExperiment is POST /admin/experiments/{key}/stop (R9). Any body is
// ignored.
func stopExperiment(logger *slog.Logger, svc ExperimentService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := chi.URLParam(r, "key")
		if err := experiment.ValidateKey(key); err != nil {
			writeValidationError(w, err)
			return
		}
		e, err := svc.Stop(r.Context(), key, now())
		if err != nil {
			writeExperimentError(w, r, logger, "stop experiment", err)
			return
		}
		writeJSON(w, http.StatusOK, dataBody{Data: toExperimentJSON(e)})
	}
}

type experimentResultJSON struct {
	Experiment  experimentJSON      `json:"experiment"`
	Verdict     experiment.Verdict  `json:"verdict"`
	Visitors    variantCountsJSON   `json:"visitors"`
	Booked      int                 `json:"booked"`
	ResultAt    *string             `json:"resultAt"`
	SplitPValue *float64            `json:"splitPValue"`
	Test        *experimentTestJSON `json:"test"`
}

type experimentTestJSON struct {
	Control    variantResultJSON `json:"control"`
	Treatment  variantResultJSON `json:"treatment"`
	Difference float64           `json:"difference"`
	Low        *float64          `json:"low"`
	High       *float64          `json:"high"`
	PValue     float64           `json:"pValue"`
}

type variantResultJSON struct {
	Visitors int     `json:"visitors"`
	Booked   int     `json:"booked"`
	Rate     float64 `json:"rate"`
}

func toExperimentResultJSON(res experiment.Result) experimentResultJSON {
	out := experimentResultJSON{
		Experiment: toExperimentJSON(res.Experiment), Verdict: res.Verdict, Visitors: variantCountsJSON(res.Visitors),
		Booked: res.Booked, ResultAt: timestamp(res.ResultAt), SplitPValue: res.SplitPValue,
	}
	if t := res.Test; t != nil {
		out.Test = &experimentTestJSON{
			Control: variantResultJSON(t.Control), Treatment: variantResultJSON(t.Treatment),
			Difference: t.Difference, Low: t.Low, High: t.High, PValue: t.PValue,
		}
	}
	return out
}

// PrintExperimentResult writes the body that the results endpoint answers
// with, indented for a person to read. cmd/simulate uses it (R16).
func PrintExperimentResult(w io.Writer, res experiment.Result) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(dataBody{Data: toExperimentResultJSON(res)})
}

// getExperimentResults is GET /admin/experiments/{key}/results (R11 to R14).
func getExperimentResults(logger *slog.Logger, svc ExperimentService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := chi.URLParam(r, "key")
		if err := experiment.ValidateKey(key); err != nil {
			writeValidationError(w, err)
			return
		}
		res, err := svc.Results(r.Context(), key, now())
		if err != nil {
			writeExperimentError(w, r, logger, "read experiment results", err)
			return
		}
		writeJSON(w, http.StatusOK, dataBody{Data: toExperimentResultJSON(res)})
	}
}

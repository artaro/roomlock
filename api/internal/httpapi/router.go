// Package httpapi wires HTTP routes and handlers.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/artaro/roomlock/api/internal/ratelimit"
)

// Pinger is anything that can report whether a dependency is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the dependencies the HTTP layer needs.
type Deps struct {
	Logger *slog.Logger
	DB     Pinger
	Hotels Hotels
	Now    func() time.Time // injectable clock for tests; defaults to time.Now

	Auth         AuthService // spec 008
	CookieSecure bool        // spec 008 R9: Secure on the session cookie

	// Per-client limits (spec 021 R4, R5; spec 016 R6). nil means no limit, in
	// tests only.
	SignInLimit, SignUpLimit, ExposureLimit *ratelimit.Limiter

	Holds    HoldService    // spec 009
	Bookings BookingService // spec 010

	Experiments ExperimentService // spec 015

	// Telemetry gives each request its ID and span, and counts it (spec 014 R2,
	// R7). nil means none of them, in tests only.
	Telemetry func(http.Handler) http.Handler
}

// NewRouter builds the HTTP handler for the API.
func NewRouter(d Deps) http.Handler {
	logger, db := d.Logger, d.DB
	if d.Now == nil {
		d.Now = time.Now
	}

	r := chi.NewRouter()
	if d.Telemetry != nil {
		r.Use(d.Telemetry)
	}
	r.Use(requestLogger(logger))
	r.Use(middleware.Recoverer)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			logger.WarnContext(req.Context(), "readiness check failed", "err", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "database": "down"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready", "database": "up"})
	})

	r.Get("/hotels", searchHotels(logger, d.Hotels, d.Now))
	r.Get("/hotels/{id}", getHotel(logger, d.Hotels, d.Now))

	// Spec 008: accounts. Every /auth and /admin response is no-store.
	requireAuth := RequireAuth(d.Auth, d.Now, logger)
	r.Route("/auth", func(r chi.Router) {
		r.Use(noStore)
		r.With(limit(d.SignUpLimit, d.Now)).Post("/signup", signUp(logger, d.Auth, d.Now, d.CookieSecure))
		r.With(limit(d.SignInLimit, d.Now)).Post("/login", logIn(logger, d.Auth, d.Now, d.CookieSecure))
		r.Post("/logout", logOut(logger, d.Auth, d.CookieSecure))
		r.With(requireAuth).Get("/me", getMe)
	})
	r.Route("/admin", func(r chi.Router) {
		r.Use(noStore, requireAuth, RequireRole("admin"))
		r.Get("/summary", getAdminSummary(logger, d.Auth, d.Now))
		// Spec 015: an admin runs the experiments.
		r.Post("/experiments", createExperiment(logger, d.Experiments, d.Now))
		r.Get("/experiments", listExperiments(logger, d.Experiments))
		r.Post("/experiments/plan", planExperiment) // spec 016
		r.Post("/experiments/{key}/stop", stopExperiment(logger, d.Experiments, d.Now))
		r.Get("/experiments/{key}/results", getExperimentResults(logger, d.Experiments, d.Now))
	})

	// Spec 015: what the web app asks for any visitor, signed in or not.
	r.Route("/experiments", func(r chi.Router) {
		r.Use(noStore)
		r.Get("/assignments", listAssignments(logger, d.Experiments))
		r.Delete("/visitor", unlinkVisitor(logger, d.Experiments)) // spec 017
		r.With(limit(d.ExposureLimit, d.Now)).Post("/{key}/exposures", recordExposure(logger, d.Experiments, d.Now))
	})

	// Spec 009: room holds, for signed-in users only.
	r.Route("/holds", func(r chi.Router) {
		r.Use(noStore, requireAuth)
		r.Post("/", createHold(logger, d.Holds, d.Now))
		r.Get("/{id}", getHold(logger, d.Holds, d.Now))
		r.Post("/{id}/release", releaseHold(logger, d.Holds, d.Now)) // spec 010
	})

	// Spec 010: bookings, for signed-in users only.
	r.Route("/bookings", func(r chi.Router) {
		r.Use(noStore, requireAuth)
		r.Post("/", createBooking(logger, d.Bookings, d.Now))
		r.Get("/", listBookings(logger, d.Bookings))
		r.Get("/{id}", getBooking(logger, d.Bookings))
		r.Post("/{id}/cancel", cancelBooking(logger, d.Bookings, d.Now))
	})

	return r
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// panicLog makes the recoverer log a panic as one line, with the request's ID,
// instead of printing it (spec 014 R7).
type panicLog struct {
	middleware.LogEntry // its Write is never called
	log                 func(msg string, args ...any)
}

func (p panicLog) Panic(v any, stack []byte) {
	p.log("panic", "err", fmt.Sprint(v), "stack", string(stack))
}

func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ctx := r.Context()
			r = middleware.WithLogEntry(r, panicLog{log: func(msg string, args ...any) { logger.ErrorContext(ctx, msg, args...) }})
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			logger.InfoContext(ctx, "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"duration_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}

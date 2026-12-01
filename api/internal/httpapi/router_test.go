package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func TestHealthEndpoints(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	tests := []struct {
		name   string
		path   string
		dbErr  error
		status int
	}{
		{"liveness is always ok", "/healthz", errors.New("db down"), http.StatusOK},
		{"ready when db is up", "/readyz", nil, http.StatusOK},
		{"not ready when db is down", "/readyz", errors.New("db down"), http.StatusServiceUnavailable},
		{"unknown route", "/nope", nil, http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRouter(Deps{Logger: logger, DB: fakePinger{err: tc.dbErr}})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.status {
				t.Fatalf("GET %s = %d, want %d", tc.path, rec.Code, tc.status)
			}
		})
	}
}

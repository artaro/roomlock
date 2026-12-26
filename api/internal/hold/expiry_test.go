package hold

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"
)

type fakeExpirer struct {
	mu      sync.Mutex
	results []int // what each call returns; 0 once used up
	calls   int
	batches []int
	err     error
	called  chan struct{}
}

func (f *fakeExpirer) ExpireHolds(_ context.Context, _ time.Time, batchSize int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.batches = append(f.batches, batchSize)
	defer func() {
		select {
		case f.called <- struct{}{}:
		default:
		}
	}()
	if f.err != nil {
		return 0, f.err
	}
	if len(f.results) == 0 {
		return 0, nil
	}
	n := f.results[0]
	f.results = f.results[1:]
	return n, nil
}

// Spec 009 R10: RunExpiry drains at start, normalizes bad settings, logs
// errors only while running, and stops when its context is cancelled.
func TestRunExpiry_R10_DrainsAtStartAndStopsOnCancel(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	t.Run("drains full batches at start", func(t *testing.T) {
		f := &fakeExpirer{results: []int{100, 100, 7}, called: make(chan struct{}, 10)}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			RunExpiry(ctx, f, time.Hour, 0, time.Now, logger, nil) // batchSize 0 means 100
			close(done)
		}()
		for i := 0; i < 3; i++ {
			select {
			case <-f.called:
			case <-time.After(5 * time.Second):
				t.Fatal("RunExpiry did not drain at start")
			}
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("RunExpiry did not stop on cancel")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.calls != 3 {
			t.Errorf("%d calls, want 3 (stop after the short batch)", f.calls)
		}
		for _, b := range f.batches {
			if b != ExpiryBatchSize {
				t.Errorf("batch size %d, want %d", b, ExpiryBatchSize)
			}
		}
	})

	t.Run("zero interval does not panic and ticks", func(t *testing.T) {
		f := &fakeExpirer{called: make(chan struct{}, 1)}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		RunExpiry(ctx, f, 0, 10, time.Now, logger, nil) // interval 0 means 15s; returns on timeout
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.calls != 1 {
			t.Errorf("%d calls, want 1 (the start drain only)", f.calls)
		}
	})

	t.Run("error is logged and retried on the next tick", func(t *testing.T) {
		var buf bytes.Buffer
		f := &fakeExpirer{err: errors.New("boom"), called: make(chan struct{}, 10)}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			RunExpiry(ctx, f, 10*time.Millisecond, 10, time.Now, slog.New(slog.NewTextHandler(&buf, nil)), nil)
			close(done)
		}()
		for i := 0; i < 2; i++ {
			<-f.called
		}
		cancel()
		<-done
		if !bytes.Contains(buf.Bytes(), []byte("expire holds")) {
			t.Errorf("log = %q, want the error logged", buf.String())
		}
	})
}

// Spec 014 R4: swept is called once per drain without an error, however many
// batches it took, and never for one that failed.
func TestMetrics_R4_SweptOnlyWithoutError(t *testing.T) {
	broken := errors.New("injected")
	calls := []struct {
		n   int
		err error
	}{
		{10, nil}, {3, nil}, // one drain in two batches
		{0, broken},
		{10, nil}, {0, broken}, // fails halfway
		{0, nil}, // nothing due
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := 0
	var sweptAfter []int
	RunExpiry(ctx, expirerFunc(func(context.Context, time.Time, int) (int, error) {
		c := calls[call]
		call++
		if call == len(calls) {
			cancel()
		}
		return c.n, c.err
	}), time.Millisecond, 10, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), func() { sweptAfter = append(sweptAfter, call) })
	if want := []int{2, 6}; !slices.Equal(sweptAfter, want) {
		t.Errorf("swept after calls %v, want %v", sweptAfter, want)
	}
}

type expirerFunc func(ctx context.Context, now time.Time, batchSize int) (int, error)

func (f expirerFunc) ExpireHolds(ctx context.Context, now time.Time, batchSize int) (int, error) {
	return f(ctx, now, batchSize)
}

package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lakeshore-Labs/gbash/commands"
	"github.com/Lakeshore-Labs/gbash/internal/builtins"
)

// floodWrites bounds flood, so that a regression ends the test instead of leaving a writer running.
const floodWrites = 1_000_000

// floodRegistry has flood, a command that never checks its context and writes to stream until a write fails, calling
// first after its first write. It records the error its writes ended with.
func floodRegistry(t *testing.T, stream string, first func(), ended *error) *builtins.Registry {
	t.Helper()
	registry := builtins.DefaultRegistry()
	if err := registry.Register(commands.DefineCommand("flood", func(_ context.Context, inv *commands.Invocation) error {
		out := inv.Stdout
		if stream == "stderr" {
			out = inv.Stderr
		}
		for i := range floodWrites {
			if _, err := out.Write([]byte("y\n")); err != nil {
				*ended = err
				return err
			}
			if i == 0 && first != nil {
				first()
			}
		}
		*ended = errors.New("every write succeeded")
		return nil
	})); err != nil {
		t.Fatalf("Register(flood) error = %v", err)
	}
	return registry
}

// countingWriter counts the writes that reach it, and calls first at the first.
type countingWriter struct {
	mu     sync.Mutex
	writes int
	first  func()
	text   strings.Builder
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes++
	if w.writes == 1 && w.first != nil {
		w.first()
	}
	return w.text.Write(p)
}

// A command that never checks its context stops at its first write after the run is canceled, to the caller's
// stdout or stderr or to a capture alone, and the run is reported as canceled.
func TestACanceledRunsOutputEnds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, stream string
		writer       bool
	}{
		{"stdout", "stdout", true},
		{"stderr", "stderr", true},
		{"captured stdout", "stdout", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var ended error
			req := &ExecutionRequest{Script: "flood\n"}
			out := &countingWriter{first: cancel}
			first := func() {}
			if tc.writer {
				req.Stdout, req.Stderr = out, out
			} else {
				first = cancel
			}
			result, err := newRuntime(t, &Config{Registry: floodRegistry(t, tc.stream, first, &ended)}).Run(ctx, req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !errors.Is(ended, context.Canceled) {
				t.Fatalf("flood's writes ended with %v, want context.Canceled", ended)
			}
			if tc.writer && out.writes != 1 {
				t.Errorf("%d writes reached the caller, want 1", out.writes)
			}
			if result.ExitCode != 130 {
				t.Errorf("ExitCode = %d, want 130", result.ExitCode)
			}
		})
	}
}

// A run whose deadline passes while a command that never checks its context writes is reported as timed out.
func TestATimedOutRunsOutputEnds(t *testing.T) {
	t.Parallel()
	var ended error
	result, err := newRuntime(t, &Config{Registry: floodRegistry(t, "stdout", func() { time.Sleep(50 * time.Millisecond) }, &ended)}).
		Run(context.Background(), &ExecutionRequest{Script: "flood\n", Timeout: 20 * time.Millisecond, Stdout: &countingWriter{}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !errors.Is(ended, context.DeadlineExceeded) {
		t.Fatalf("flood's writes ended with %v, want context.DeadlineExceeded", ended)
	}
	if result.ExitCode != 124 || !result.TimedOut {
		t.Errorf("ExitCode = %d, TimedOut = %v; want 124, true", result.ExitCode, result.TimedOut)
	}
}

// A canceled run is reported as canceled even when the command makes a success of its failed write.
func TestACanceledRunIsNotASuccess(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := newRuntime(t, &Config{}).Run(ctx, &ExecutionRequest{Script: "! head -c 65536 /dev/zero\n", Stdout: &countingWriter{first: cancel}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.ExitCode != 130 {
		t.Errorf("ExitCode = %d, want 130", result.ExitCode)
	}
}

// A nested run's own deadline does not end its caller's output: what it wrote before is kept.
func TestANestedTimeoutKeepsItsOutput(t *testing.T) {
	t.Parallel()
	out := &countingWriter{}
	result, err := newRuntime(t, &Config{}).Run(context.Background(), &ExecutionRequest{
		Script: "timeout 0.2 bash -c 'echo ready; sleep 10' >/tmp/out; cat /tmp/out\n",
		Stdout: out,
		Stderr: out,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(out.text.String(), "ready") {
		t.Errorf("the output %q lost what the nested run wrote before its timeout", out.text.String())
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", result.ExitCode)
	}
}

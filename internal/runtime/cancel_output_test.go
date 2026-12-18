package runtime

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Lakeshore-Labs/gbash/commands"
	"github.com/Lakeshore-Labs/gbash/internal/builtins"
)

// A command that never checks its context still stops when the request is canceled: its next write to the caller's
// stdout or stderr fails.
func TestACanceledCommandsOutputFails(t *testing.T) {
	t.Parallel()
	for _, stream := range []string{"stdout", "stderr"} {
		t.Run(stream, func(t *testing.T) {
			t.Parallel()
			registry := builtins.DefaultRegistry()
			if err := registry.Register(commands.DefineCommand("flood", func(_ context.Context, inv *commands.Invocation) error {
				out := inv.Stdout
				if stream == "stderr" {
					out = inv.Stderr
				}
				for {
					if _, err := out.Write([]byte("y\n")); err != nil {
						return err
					}
				}
			})); err != nil {
				t.Fatalf("Register(flood) error = %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(50*time.Millisecond, cancel)
			done := make(chan error, 1)
			go func() {
				_, err := newRuntime(t, &Config{Registry: registry}).Run(ctx, &ExecutionRequest{Script: "flood\n", Stdout: io.Discard, Stderr: io.Discard})
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Fatalf("Run() error = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the command was still writing 5s after the cancel")
			}
		})
	}
}

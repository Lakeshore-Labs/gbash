package runtime

import (
	"context"
	"errors"
	"io"
	stdfs "io/fs"
	"sync/atomic"
)

// An outputGuard ends a top-level run's output when the run's context ends: each write fails from then on, so that
// a command that does not check its context stops at its next write. It records that it refused one, so that the run
// is reported as canceled or timed out, whatever exit status the command made of the failed write. A nested run (bash
// -c, a command's Exec) writes through its caller's output and has none of its own: its own context, such as one a
// timeout command bounds, does not end what its caller writes.
type outputGuard struct {
	ctx     context.Context //nolint:containedctx // intentional: the run's context, which ends its output
	refused atomic.Bool
}

func (g *outputGuard) check() error {
	if g == nil {
		return nil
	}
	if err := g.ctx.Err(); err != nil {
		g.refused.Store(true)
		return err
	}
	return nil
}

// Refused is whether a write was refused because the run's context had ended.
func (g *outputGuard) Refused() bool { return g != nil && g.refused.Load() }

// guardedCapture is a top-level run's captured output when the caller gave no writer for it.
type guardedCapture struct {
	capture *captureBuffer
	guard   *outputGuard
}

func (w *guardedCapture) Write(p []byte) (int, error) {
	if err := w.guard.check(); err != nil {
		return 0, err
	}
	return w.capture.Write(p)
}

type capturePassthroughWriter struct {
	capture     io.Writer
	passthrough io.Writer
	guard       *outputGuard
}

type redirectedPassthrough interface {
	RedirectPath() string
	RedirectFlags() int
	RedirectOffset() int64
}

type captureRedirectedWriter struct {
	*capturePassthroughWriter
	redirected redirectedPassthrough
}

// newCapturePassthroughWriter copies what a command writes to capture and to passthrough, the caller's writer, and
// fails once guard says the run has ended; guard is nil for a nested run.
func newCapturePassthroughWriter(capture *captureBuffer, passthrough io.Writer, guard *outputGuard) io.Writer {
	if passthrough == nil {
		if guard == nil {
			return capture
		}
		return &guardedCapture{capture: capture, guard: guard}
	}
	base := &capturePassthroughWriter{
		capture:     capture,
		passthrough: passthrough,
		guard:       guard,
	}
	if redirected, ok := passthrough.(redirectedPassthrough); ok {
		return &captureRedirectedWriter{
			capturePassthroughWriter: base,
			redirected:               redirected,
		}
	}
	return base
}

func (w *capturePassthroughWriter) Write(p []byte) (int, error) {
	if err := w.guard.check(); err != nil {
		return 0, err
	}
	if _, err := w.capture.Write(p); err != nil {
		return 0, err
	}
	return w.passthrough.Write(p)
}

func (w *capturePassthroughWriter) Stat() (stdfs.FileInfo, error) {
	if file, ok := w.passthrough.(interface {
		Stat() (stdfs.FileInfo, error)
	}); ok {
		return file.Stat()
	}
	return nil, errors.New("stat unsupported")
}

func (w *capturePassthroughWriter) Seek(offset int64, whence int) (int64, error) {
	if seeker, ok := w.passthrough.(io.Seeker); ok {
		return seeker.Seek(offset, whence)
	}
	return 0, errors.New("seek unsupported")
}

func (w *capturePassthroughWriter) Fd() uintptr {
	if file, ok := w.passthrough.(interface{ Fd() uintptr }); ok {
		return file.Fd()
	}
	return 0
}

func (w *captureRedirectedWriter) RedirectPath() string {
	return w.redirected.RedirectPath()
}

func (w *captureRedirectedWriter) RedirectFlags() int {
	return w.redirected.RedirectFlags()
}

func (w *captureRedirectedWriter) RedirectOffset() int64 {
	return w.redirected.RedirectOffset()
}

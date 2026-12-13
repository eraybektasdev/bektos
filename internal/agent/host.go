// Package agent contains the privileged side of the panel: a root helper that
// listens on a unix socket and performs a small, fixed set of typed operations.
package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Host abstracts every side effect so provisioning can be unit-tested.
// Commands are always executed without a shell (argv only).
type Host interface {
	Run(ctx context.Context, stdin string, name string, args ...string) (string, error)
	WriteFile(path string, data []byte, mode os.FileMode) error
	Remove(path string) error
}

// OSHost executes against the real machine.
type OSHost struct{}

type longRunKey struct{}

const (
	runDefaultLimit = 10 * time.Minute
	runLongLimit    = 3 * time.Hour
	// runWaitDelay bounds how long Run waits for the output pipes after the command was killed or ended.
	runWaitDelay = 5 * time.Second
	// runOutHead / runOutTail: a command's output is kept only up to this much (head for parsing, tail for errors).
	runOutHead = 1 << 20
	runOutTail = 4 << 10
)

// longCtx marks commands that may legitimately run for hours (importing a multi-GB SQL dump); everything else keeps the
// 10 minute ceiling.
func longCtx(ctx context.Context) context.Context { return limitCtx(ctx, runLongLimit) }

// limitCtx sets the ceiling OSHost.Run applies to commands started with ctx (default 10 minutes).
func limitCtx(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, longRunKey{}, d)
}

// longIfUnset allows a long run unless the caller already chose a ceiling (limitCtx): a bounded caller, such as the WordPress
// toolkit's 20 minute cap, keeps its bound when it reaches a backup.
func longIfUnset(ctx context.Context) context.Context {
	if _, ok := ctx.Value(longRunKey{}).(time.Duration); ok {
		return ctx
	}
	return longCtx(ctx)
}

// exitCode is the exit status of a failed command run through Host.Run, -1 when err does not carry one.
func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// capBuf keeps the first runOutHead bytes and the last runOutTail bytes of what is written, so a chatty or hostile
// command cannot grow the agent's memory without bound.
type capBuf struct {
	head, tail []byte
	dropped    bool
}

func (b *capBuf) Write(p []byte) (int, error) {
	n := len(p)
	if room := runOutHead - len(b.head); room > 0 {
		k := min(room, len(p))
		b.head = append(b.head, p[:k]...)
		p = p[k:]
	}
	if len(p) > 0 {
		b.dropped = true
		b.tail = append(b.tail, p...)
		if len(b.tail) > runOutTail {
			b.tail = append(b.tail[:0], b.tail[len(b.tail)-runOutTail:]...)
		}
	}
	return n, nil
}

func (b *capBuf) String() string {
	if b.dropped {
		return string(b.head) + "\n[... çıktı kırpıldı ...]\n" + string(b.tail)
	}
	return string(b.head)
}

// newCommand prepares a command the way every Run variant needs it: time ceiling, own process group (the whole group is
// killed on cancel), minimal environment, stdin text. The returned cancel must be called when the command is done.
func newCommand(ctx context.Context, stdin, name string, args []string) (*exec.Cmd, context.CancelFunc) {
	limit := runDefaultLimit
	if d, ok := ctx.Value(longRunKey{}).(time.Duration); ok && d > 0 {
		limit = d
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil { // the group; fall back to the process
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = runWaitDelay
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd, cancel
}

// Run executes name with a time ceiling. The command gets its own process group and the whole group is killed when
// the ceiling (or ctx) ends: a child that outlives its wrapper (runuser, env, sh -c) can neither keep running nor
// keep the output pipe open, which would otherwise block Run (and every caller holding the agent lock) for as long
// as the child lives. WaitDelay is the last resort if something still holds the pipe.
//
// The output is capped (capBuf: first 1 MiB + last 4 KiB, with a marker line in between). Callers that must see EVERY
// line of a possibly huge listing (archive contents) use RunLines / runLines instead, never Run.
func (OSHost) Run(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	cmd, cancel := newCommand(ctx, stdin, name, args)
	defer cancel()
	out := &capBuf{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		// Never include stdin (may hold passwords); output is trimmed.
		full := strings.TrimSpace(out.String())
		msg := full
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		if len(full) > 1<<20 {
			full = full[:1<<20]
		}
		return full, fmt.Errorf("%s: %w: %s", name, err, msg) // output is returned too: callers may parse it; %w keeps the exit code readable (exitCode)
	}
	return strings.TrimSpace(out.String()), nil
}

// runLineMax is the longest single output line RunLines accepts (a longer one is an error, never silently cut).
const runLineMax = 1 << 20

// errLineTooLong is returned by RunLines when one output line exceeds runLineMax.
var errLineTooLong = errors.New("çıktı satırı çok uzun")

// lineRunner is an optional Host capability: run a command and hand its standard output to fn one line at a time, as it
// is produced. Nothing is truncated and nothing is kept (memory use is one line), so it is the way to read listings
// that may exceed what Run keeps (a 100000 member `tar -tv` is several MiB). Standard error is NOT part of the lines.
// Hosts without it (unit-test fakes) fall back to Run in runLines.
type lineRunner interface {
	RunLines(ctx context.Context, name string, args []string, fn func(line string) error) error
}

// runLines streams the standard output of name to fn line by line (no trailing newline; empty lines are passed too).
// fn returning an error stops the command and that error is returned. Any other failure (non-zero exit, timeout) is
// an error as well: a caller doing a safety check must treat it as "not verified".
func runLines(ctx context.Context, h Host, name string, args []string, fn func(line string) error) error {
	if r, ok := h.(lineRunner); ok {
		return r.RunLines(ctx, name, args, fn)
	}
	out, err := h.Run(ctx, "", name, args...)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if e := fn(line); e != nil {
			return e
		}
	}
	return nil
}

// lineWriter splits what is written into lines for fn. After fn (or the line limit) fails, every further write fails and
// stop is called so the command does not keep running.
type lineWriter struct {
	buf  []byte
	fn   func(string) error
	stop func()
	err  error
}

func (w *lineWriter) fail(e error) (int, error) {
	w.err = e
	w.stop()
	return 0, e
}

func (w *lineWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if len(w.buf)+len(p) > runLineMax {
				return w.fail(errLineTooLong)
			}
			w.buf = append(w.buf, p...)
			return n, nil
		}
		line := p[:i]
		if len(w.buf) > 0 {
			if len(w.buf)+len(line) > runLineMax {
				return w.fail(errLineTooLong)
			}
			w.buf = append(w.buf, line...)
			line = w.buf
		} else if len(line) > runLineMax {
			return w.fail(errLineTooLong)
		}
		if e := w.fn(string(line)); e != nil {
			return w.fail(e)
		}
		w.buf = w.buf[:0]
		p = p[i+1:]
	}
	return n, nil
}

// flush hands over a last line that had no trailing newline.
func (w *lineWriter) flush() {
	if w.err == nil && len(w.buf) > 0 {
		if e := w.fn(string(w.buf)); e != nil {
			w.err = e
		}
		w.buf = w.buf[:0]
	}
}

// RunLines is the streaming variant of Run (see lineRunner): same time ceiling, process-group kill and environment.
func (OSHost) RunLines(ctx context.Context, name string, args []string, fn func(line string) error) error {
	cmd, cancel := newCommand(ctx, "", name, args)
	defer cancel()
	w := &lineWriter{fn: fn, stop: cancel}
	errOut := &capBuf{}
	cmd.Stdout, cmd.Stderr = w, errOut
	runErr := cmd.Run()
	if runErr == nil {
		w.flush()
	}
	if w.err != nil {
		return w.err // fn's own refusal (or the line limit) is the real reason, whatever the killed command reported
	}
	if runErr != nil {
		msg := strings.TrimSpace(errOut.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("%s: %w: %s", name, runErr, msg)
	}
	return nil
}

// WriteFile replaces path atomically. The temporary file gets a random name and is created with O_EXCL|O_NOFOLLOW, so a
// link planted at a guessable "<path>.tmp" by a site user can never redirect the (root) write to another file; the
// final rename replaces a link at path itself instead of following it. For directories a tenant can write to, use
// WriteFileOwned, which also refuses links in the directory chain.
func (OSHost) WriteFile(path string, data []byte, mode os.FileMode) error {
	suffix, err := randHex(6)
	if err != nil {
		return err
	}
	tmp := path + "." + suffix + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	mode, uid, gid := tightenConf(path, mode)
	if err := writeAndChmod(f, data, mode, uid, gid); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// writeAndChmod writes data, sets the mode (and the owner when uid >= 0) on the open descriptor and closes it.
func writeAndChmod(f *os.File, data []byte, mode os.FileMode, uid, gid int) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil && uid >= 0 {
		err = f.Chown(uid, gid)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (OSHost) Remove(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func osMode(m uint32) os.FileMode { return os.FileMode(m) }

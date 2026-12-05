// Package agent contains the privileged side of the panel: a root helper that
// listens on a unix socket and performs a small, fixed set of typed operations.
package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

func (OSHost) Run(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8"}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		// Never include stdin (may hold passwords); output is trimmed.
		msg := strings.TrimSpace(out.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		full := strings.TrimSpace(out.String())
		if len(full) > 1<<20 {
			full = full[:1<<20]
		}
		return full, fmt.Errorf("%s: %v: %s", name, err, msg) // output is returned too: callers may parse it
	}
	return strings.TrimSpace(out.String()), nil
}

func (OSHost) WriteFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (OSHost) Remove(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func osMode(m uint32) os.FileMode { return os.FileMode(m) }

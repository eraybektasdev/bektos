package agent

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A wrapper that forks a child and waits (runuser, env, sh -c ...): when the time ceiling hits, Run must return
// promptly and the child must be gone, not keep the output pipe open (and the caller's lock held) until it ends.
func TestOSHostRunKillsProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	out, err := OSHost{}.Run(ctx, "", "sh", "-c", "sleep 30 & echo $!; wait")
	if err == nil {
		t.Fatal("zaman aşımı hata vermeli")
	}
	if d := time.Since(t0); d > 4*time.Second {
		t.Fatalf("Run zaman aşımından sonra %v bekledi (çocuk süreç boruyu tutuyor)", d)
	}
	pid, e := strconv.Atoi(strings.Fields(out + " x")[0])
	if e != nil {
		t.Fatalf("çocuk pid okunamadı: %q", out)
	}
	for i := 0; i < 40; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("çocuk süreç zaman aşımından sonra hâlâ çalışıyor")
}

func TestOSHostRunLimitCtx(t *testing.T) {
	ctx := limitCtx(context.Background(), 300*time.Millisecond)
	t0 := time.Now()
	if _, err := (OSHost{}).Run(ctx, "", "sleep", "20"); err == nil || time.Since(t0) > 4*time.Second {
		t.Fatalf("limitCtx tavanı uygulanmadı: err=%v süre=%v", err, time.Since(t0))
	}
}

func TestOSHostRunCapsOutput(t *testing.T) {
	out, err := OSHost{}.Run(context.Background(), "", "sh", "-c", "head -c 3000000 /dev/zero | tr '\\0' a; echo SON")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > runOutHead+runOutTail+100 {
		t.Fatalf("çıktı sınırlanmadı: %d bayt", len(out))
	}
	if !strings.HasSuffix(out, "SON") {
		t.Error("çıktının sonu (hata ayıklama için) korunmalı")
	}
}

package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/remote"
	"github.com/bektos/bektos/internal/s3"
	"github.com/bektos/bektos/internal/sites"
)

// realExit returns what a failed command's error looks like: an *exec.ExitError with this status.
func realExit(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if err == nil {
		t.Fatal("expected a failing command")
	}
	return err
}

func TestOSHostRunKeepsExitCode(t *testing.T) {
	_, err := OSHost{}.Run(context.Background(), "", "sh", "-c", "echo hata >&2; exit 1")
	if exitCode(err) != 1 || !strings.Contains(err.Error(), "hata") {
		t.Fatalf("code %d: %v", exitCode(err), err)
	}
	if _, err := (OSHost{}).Run(context.Background(), "", "sh", "-c", "exit 2"); exitCode(err) != 2 {
		t.Fatalf("code %d: %v", exitCode(err), err)
	}
	if _, err := (OSHost{}).Run(context.Background(), "", "bektos-yok-boyle-bir-komut"); exitCode(err) != -1 {
		t.Fatalf("a command that cannot start has no exit code: %v", err)
	}
	if exitCode(nil) != -1 || exitCode(fmt.Errorf("düz hata")) != -1 {
		t.Fatal("plain errors carry no exit code")
	}
}

// tarHost makes every archive-creating tar end with the given error; it records the ceiling each command ran under.
type tarHost struct {
	*bkHost
	tarErr  error
	ceiling map[string]time.Duration // first word of the command -> limit seen in its context
}

func (h *tarHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if d, ok := ctx.Value(longRunKey{}).(time.Duration); ok && name == "tar" {
		if h.ceiling == nil {
			h.ceiling = map[string]time.Duration{}
		}
		h.ceiling[strings.Join(args, " ")] = d
	}
	if name == "tar" && h.tarErr != nil && strings.Contains(strings.Join(args, " "), "-czf") && !strings.Contains(strings.Join(args, " "), "-xzf") {
		h.rec(name + " " + strings.Join(args, " "))
		return "", fmt.Errorf("tar: %w: tar: dosya okunurken değişti", h.tarErr)
	}
	return h.bkHost.Run(ctx, stdin, name, args...)
}

// GNU tar exits 1 when a file changed while it was read (a log, a cache): the archive is still good.
func TestBackupTarExit1IsSuccess(t *testing.T) {
	for _, tc := range []struct {
		name string
		host *bkHost
	}{
		{"wordpress", &bkHost{fakeHost: newFake(), wp: true}},
		{"app", &bkHost{fakeHost: newFake(), app: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &tarHost{bkHost: tc.host, tarErr: realExit(t, 1)}
			b, err := (&Linux{H: h}).Backup("ornek.com")
			if err != nil {
				t.Fatalf("exit status 1 means 'file changed as we read it', not failure: %v", err)
			}
			if !ValidBackupName(b.Name) || !h.has("mv -- ") {
				t.Fatalf("the archive must be published: %v", h.cmds)
			}
			if h.has("rm -f -- ") && strings.Contains(strings.Join(h.cmds, "\n"), "rm -f -- "+backupRoot) {
				t.Fatalf("a good archive must not be deleted: %v", h.cmds)
			}
		})
	}
}

func TestBackupTarRealFailureStillFails(t *testing.T) {
	for _, code := range []int{2, 127} {
		h := &tarHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}, tarErr: realExit(t, code)}
		if _, err := (&Linux{H: h}).Backup("ornek.com"); err == nil {
			t.Fatalf("tar exit %d must fail the backup", code)
		}
		if h.has("mv -- ") || !h.has("rm -f -- ") {
			t.Fatalf("a failed archive must not be published and must be removed: %v", h.cmds)
		}
	}
	h := &tarHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}, tarErr: fmt.Errorf("başlatılamadı")} // no exit code at all
	if _, err := (&Linux{H: h}).Backup("ornek.com"); err == nil {
		t.Fatal("an error without an exit status must fail the backup")
	}
}

// Backups and restores of big sites ran under the 10 minute default ceiling.
func TestBackupAndRestoreRunWithLongCeiling(t *testing.T) {
	h := &tarHost{bkHost: &bkHost{fakeHost: newFake(), wp: true, archives: "20200101000000.tar.gz", listing: "db.sql\npublic/wp-config.php\npublic/index.php"}}
	l := &Linux{H: h}
	if _, err := l.Backup("ornek.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Restore("ornek.com", "20200101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if len(h.ceiling) == 0 {
		t.Fatal("no tar command seen")
	}
	for cmd, d := range h.ceiling {
		if d < time.Hour {
			t.Errorf("tar %s runs under a %v ceiling", cmd, d)
		}
	}
	if _, err := (&Linux{H: h}).BackupAdmin("ornek.com", sites.BackupOp{Op: "create", Scope: sites.BackupScopeFiles}); err != nil {
		t.Fatal(err)
	}
	for cmd, d := range h.ceiling {
		if d < time.Hour {
			t.Errorf("tar %s runs under a %v ceiling", cmd, d)
		}
	}
}

// A caller that chose a bound (the WordPress toolkit's 20 minute cap) keeps it through the backup it triggers.
func TestBackupKeepsACallersCeiling(t *testing.T) {
	h := &tarHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}}
	ctx := limitCtx(context.Background(), 20*time.Minute)
	if _, err := (&Linux{H: h}).backupLocked(ctx, "ornek.com", false); err != nil {
		t.Fatal(err)
	}
	for cmd, d := range h.ceiling {
		if d != 20*time.Minute {
			t.Errorf("tar %s: ceiling %v, want the caller's 20m", cmd, d)
		}
	}
	if len(h.ceiling) == 0 {
		t.Fatal("no tar command seen")
	}
}

func TestBackupOpsGetLongConnectionDeadlines(t *testing.T) {
	for _, req := range []Request{
		{Op: "backup"}, {Op: "restore"}, {Op: "backupx"},
		{Op: "remote", Remote: &sites.RemoteOp{Op: "upload"}},
	} {
		if !isBackupLongOp(req) {
			t.Errorf("%s must run under the long deadline (agent and panel side), 15 minutes cut big sites off", req.Op)
		}
	}
	for _, req := range []Request{{Op: "backups"}, {Op: "remote", Remote: &sites.RemoteOp{Op: "list"}}, {Op: "remote"}, {Op: "delbackup"}} {
		if isBackupLongOp(req) {
			t.Errorf("%s must keep the short deadline", req.Op)
		}
	}
	if backupCallLimit <= backupOpLimit+5*time.Minute {
		t.Fatal("the panel must wait longer than the agent's own deadline, never give up first")
	}
}

// --- remote settings: a blank passphrase means "unchanged" ---

type memObjStore struct{ objs map[string][]byte }

func (m *memObjStore) Put(_ context.Context, k string, r io.Reader, _ int64) error {
	b, _ := io.ReadAll(r)
	m.objs[k] = b
	return nil
}
func (m *memObjStore) Get(_ context.Context, k string) (io.ReadCloser, int64, error) {
	b, ok := m.objs[k]
	if !ok {
		return nil, 0, io.EOF
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}
func (m *memObjStore) Delete(_ context.Context, k string) error          { delete(m.objs, k); return nil }
func (m *memObjStore) List(context.Context, string) ([]s3.Object, error) { return nil, nil }

func remoteLinux(t *testing.T) *Linux {
	t.Helper()
	old := remoteConf
	remoteConf = filepath.Join(t.TempDir(), "remote.json")
	t.Cleanup(func() { remoteConf = old })
	return &Linux{H: newFake(), NewStore: func(remote.Config) remote.ObjectStore { return &memObjStore{objs: map[string][]byte{}} }}
}

func remoteForm(pass string) *sites.RemoteConfig {
	return &sites.RemoteConfig{Region: "auto", Bucket: "yedek-kovasi", AccessKey: "AKEXAMPLE1", SecretKey: "gizli-anahtar-1", Passphrase: pass, Keep: 14}
}

func savedRemote(t *testing.T) remote.Config {
	t.Helper()
	c, ok, err := remote.Load(remoteConf)
	if err != nil || !ok {
		t.Fatalf("saved config: %v %v", ok, err)
	}
	return c
}

func TestRemoteSetBlankPassphraseKeepsEncryption(t *testing.T) {
	l := remoteLinux(t)
	if _, err := l.Remote(sites.RemoteOp{Op: "set", Config: remoteForm("uzun-bir-parola-123")}); err != nil {
		t.Fatal(err)
	}
	// the admin only changes the retention count: secret key and passphrase fields come back blank
	form := remoteForm("")
	form.SecretKey = ""
	form.Keep = 30
	res, err := l.Remote(sites.RemoteOp{Op: "set", Config: form})
	if err != nil {
		t.Fatal(err)
	}
	c := savedRemote(t)
	if c.Passphrase != "uzun-bir-parola-123" || c.SecretKey != "gizli-anahtar-1" || c.Keep != 30 {
		t.Fatalf("blank passphrase/secret must keep the stored ones: %+v", c)
	}
	if !res.Status.Encrypted {
		t.Fatal("status must still report encryption")
	}
	// a new passphrase replaces the old one
	if _, err := l.Remote(sites.RemoteOp{Op: "set", Config: remoteForm("baska-bir-parola-456")}); err != nil {
		t.Fatal(err)
	}
	if savedRemote(t).Passphrase != "baska-bir-parola-456" {
		t.Fatal("an entered passphrase must replace the stored one")
	}
}

func TestRemoteSetClearPassphraseIsExplicit(t *testing.T) {
	l := remoteLinux(t)
	if _, err := l.Remote(sites.RemoteOp{Op: "set", Config: remoteForm("uzun-bir-parola-123")}); err != nil {
		t.Fatal(err)
	}
	form := remoteForm("uzun-bir-parola-123")
	form.ClearPassphrase = true
	if _, err := l.Remote(sites.RemoteOp{Op: "set", Config: form}); err == nil {
		t.Fatal("a passphrase and 'turn encryption off' together is contradictory")
	}
	if savedRemote(t).Passphrase == "" {
		t.Fatal("a rejected request must not change the config")
	}
	form = remoteForm("")
	form.ClearPassphrase = true
	res, err := l.Remote(sites.RemoteOp{Op: "set", Config: form})
	if err != nil {
		t.Fatal(err)
	}
	if savedRemote(t).Passphrase != "" || res.Status.Encrypted {
		t.Fatal("clear_passphrase must switch encryption off")
	}
}

func TestRemoteFirstSetWithoutPassphraseIsUnencrypted(t *testing.T) {
	l := remoteLinux(t)
	res, err := l.Remote(sites.RemoteOp{Op: "set", Config: remoteForm("")})
	if err != nil || res.Status.Encrypted {
		t.Fatalf("%v %+v", err, res.Status)
	}
	if _, statErr := os.Stat(remoteConf); statErr != nil {
		t.Fatal(statErr)
	}
}

// --- application restore: set the live files aside, put them back on failure ---

type failFuncHost struct {
	*bkHost
	failIf func(cmd string) bool
}

func (h *failFuncHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	if h.failIf != nil && h.failIf(c) {
		h.rec(c)
		return "", fmt.Errorf("boom")
	}
	return h.bkHost.Run(ctx, stdin, name, args...)
}

func countCmd(h *fakeHost, exact string) (n int) {
	for _, c := range h.cmds {
		if c == exact {
			n++
		}
	}
	return n
}

const appListing = ".env\nreleases/20200101/\ncurrent"

func appPaths() (home, stage, old string) {
	home = sitesRoot + "/ornek.com"
	stage = sitesRoot + "/.restore-ornek.com"
	return home, stage, stage + "/.old"
}

func TestRestoreAppRollsBackWhenASwapFails(t *testing.T) {
	home, stage, old := appPaths()
	h := &failFuncHost{bkHost: &bkHost{fakeHost: newFake(), app: true, archives: "20200101000000.tar.gz", listing: appListing},
		failIf: func(c string) bool { return strings.HasPrefix(c, "mv -T -- "+stage+"/current ") }} // the last one fails
	_, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz")
	if err == nil {
		t.Fatal("expected the swap error")
	}
	// the live files were only moved, never deleted, and are moved back
	if h.has("rm -rf -- "+home+"/releases") && idx(h.fakeHost, "rm -rf -- "+home+"/releases") < idx(h.fakeHost, "mv -T -- "+stage+"/releases "+home+"/releases") {
		t.Fatalf("live files must not be deleted before the new ones are in place: %v", h.cmds)
	}
	for _, p := range []string{"releases", ".env", "current"} {
		if !h.has("mv -T -- " + home + "/" + p + " " + old + "/" + p) {
			t.Errorf("live %s must be set aside first: %v", p, h.cmds)
		}
		if !h.has("mv -T -- " + old + "/" + p + " " + home + "/" + p) {
			t.Errorf("live %s must be put back after the failure: %v", p, h.cmds)
		}
	}
	// the new ones that had already been placed are removed so the old ones can return
	if !h.has("rm -rf -- "+home+"/releases") || !h.has("rm -rf -- "+home+"/.env") {
		t.Errorf("placed files must be cleared before rollback: %v", h.cmds)
	}
	if idx(h.fakeHost, "systemctl start bektos-app-") < idx(h.fakeHost, "systemctl stop bektos-app-") || !h.has("systemctl start bektos-app-") {
		t.Fatalf("the service must be started again after a failed restore: %v", h.cmds)
	}
	if countCmd(h.fakeHost, "rm -rf -- "+stage) != 2 { // once before unpacking, once to clean up
		t.Fatal("after a clean rollback the stage is removed")
	}
}

func TestRestoreAppKeepsOldFilesWhenRollbackFails(t *testing.T) {
	home, stage, old := appPaths()
	h := &failFuncHost{bkHost: &bkHost{fakeHost: newFake(), app: true, archives: "20200101000000.tar.gz", listing: appListing},
		failIf: func(c string) bool {
			return strings.HasPrefix(c, "mv -T -- "+stage+"/.env ") || strings.HasPrefix(c, "mv -T -- "+old+"/.env ")
		}}
	_, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz")
	if err == nil || !strings.Contains(err.Error(), old) {
		t.Fatalf("the error must say where the old files are: %v", err)
	}
	if countCmd(h.fakeHost, "rm -rf -- "+stage) != 1 { // only the one before unpacking
		t.Fatalf("the stage holds the only copy of the old files, it must not be deleted: %v", h.cmds)
	}
	if !h.has("mv -T -- " + old + "/releases " + home + "/releases") {
		t.Fatal("what can be restored must still be restored")
	}
}

func TestRestoreAppIncompleteArchiveTouchesNothing(t *testing.T) {
	for _, listing := range []string{"releases/20200101/\ncurrent", "releases/20200101/\n.env", ".env\ncurrent"} {
		h := &bkHost{fakeHost: newFake(), app: true, archives: "20200101000000.tar.gz", listing: listing}
		if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
			t.Fatalf("an application archive without releases, .env and current must be refused: %q", listing)
		}
		if h.has("systemctl stop") || h.has("rm -rf -- "+sitesRoot+"/ornek.com/") || h.has("-xzf") {
			t.Fatalf("nothing may be stopped, deleted or unpacked: %v", h.cmds)
		}
	}
}

func TestRestoreAppStopFailureChangesNothing(t *testing.T) {
	h := &bkHost{fakeHost: newFake(), app: true, archives: "20200101000000.tar.gz", listing: appListing}
	h.failOn = "systemctl stop"
	if _, err := (&Linux{H: h}).Restore("ornek.com", "20200101000000.tar.gz"); err == nil {
		t.Fatal("a service that cannot be stopped must abort the restore")
	}
	home, _, _ := appPaths()
	if h.has("mv -T -- "+home) || h.has("rm -rf -- "+home) {
		t.Fatalf("the live files must be untouched: %v", h.cmds)
	}
}

// Callers that start a backup with a plain context (the WordPress updater, DB tools, push) also get the long ceiling.
func TestBackupLockedWithPlainContextIsLong(t *testing.T) {
	h := &tarHost{bkHost: &bkHost{fakeHost: newFake(), wp: true}}
	if _, err := (&Linux{H: h}).backupLocked(context.Background(), "ornek.com", false); err != nil {
		t.Fatal(err)
	}
	if len(h.ceiling) == 0 {
		t.Fatal("no tar command seen")
	}
	for cmd, d := range h.ceiling {
		if d < time.Hour {
			t.Errorf("tar %s runs under a %v ceiling", cmd, d)
		}
	}
}

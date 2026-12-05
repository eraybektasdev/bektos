package remote

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/s3"
)

type memStore struct {
	objs    map[string][]byte
	failPut bool
}

func newMem() *memStore { return &memStore{objs: map[string][]byte{}} }
func (m *memStore) Put(_ context.Context, k string, r io.Reader, size int64) error {
	if m.failPut {
		return io.ErrUnexpectedEOF
	}
	b, _ := io.ReadAll(r)
	if int64(len(b)) != size {
		panic("size mismatch: Content-Length would be wrong")
	}
	m.objs[k] = b
	return nil
}
func (m *memStore) Get(_ context.Context, k string) (io.ReadCloser, int64, error) {
	b, ok := m.objs[k]
	if !ok {
		return nil, 0, io.EOF
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}
func (m *memStore) Delete(_ context.Context, k string) error { delete(m.objs, k); return nil }
func (m *memStore) List(_ context.Context, p string) ([]s3.Object, error) {
	var o []s3.Object
	for k, v := range m.objs {
		if strings.HasPrefix(k, p) {
			o = append(o, s3.Object{Key: k, Size: int64(len(v))})
		}
	}
	return o, nil
}

func setup(t *testing.T, pass string) (*Remote, *memStore) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "ornek.com"), 0o700)
	m := newMem()
	return &Remote{Store: m, Cfg: Config{Prefix: "yedek", Passphrase: pass, Keep: 3}, Dir: dir}, m
}

func write(t *testing.T, r *Remote, name, content string) {
	t.Helper()
	if err := os.WriteFile(r.local("ornek.com", name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUploadFetchPlain(t *testing.T) {
	r, m := setup(t, "")
	write(t, r, "20260101000000.tar.gz", "arsiv-icerigi")
	if err := r.Upload(context.Background(), "ornek.com", "20260101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if string(m.objs["yedek/ornek.com/20260101000000.tar.gz"]) != "arsiv-icerigi" {
		t.Fatalf("objects: %v", m.objs)
	}
	_ = os.Remove(r.local("ornek.com", "20260101000000.tar.gz")) // local copy lost
	if err := r.Fetch(context.Background(), "ornek.com", "20260101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.local("ornek.com", "20260101000000.tar.gz"))
	if string(b) != "arsiv-icerigi" {
		t.Fatalf("fetched %q", b)
	}
	if st, _ := os.Stat(r.local("ornek.com", "20260101000000.tar.gz")); st.Mode().Perm() != 0o600 {
		t.Fatalf("fetched archive must be 0600, got %v", st.Mode())
	}
}

func TestEncryptedNeverUploadsPlaintext(t *testing.T) {
	r, m := setup(t, "uzun-gizli-parola")
	secret := strings.Repeat("DB_PASSWORD=çok-gizli;", 50)
	write(t, r, "20260101000000.tar.gz", secret)
	if err := r.Upload(context.Background(), "ornek.com", "20260101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	for k, v := range m.objs {
		if !strings.HasSuffix(k, ".enc") || bytes.Contains(v, []byte("DB_PASSWORD")) {
			t.Fatalf("plaintext or wrong key leaked: %s", k)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(r.Dir, "ornek.com", ".upload-*")); len(left) != 0 {
		t.Fatalf("temp encrypted file left behind: %v", left)
	}
	_ = os.Remove(r.local("ornek.com", "20260101000000.tar.gz"))
	if err := r.Fetch(context.Background(), "ornek.com", "20260101000000.tar.gz"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.local("ornek.com", "20260101000000.tar.gz"))
	if string(b) != secret {
		t.Fatal("decrypted content differs")
	}
	l, _ := r.List(context.Background(), "ornek.com")
	if len(l) != 1 || l[0].Name != "20260101000000.tar.gz" {
		t.Fatalf("list should hide the .enc suffix: %v", l)
	}
}

func TestFetchFailuresLeaveNothing(t *testing.T) {
	r, _ := setup(t, "uzun-gizli-parola")
	write(t, r, "20260101000000.tar.gz", "veri")
	_ = r.Upload(context.Background(), "ornek.com", "20260101000000.tar.gz")
	_ = os.Remove(r.local("ornek.com", "20260101000000.tar.gz"))

	wrong := &Remote{Store: r.Store, Dir: r.Dir, Cfg: Config{Prefix: "yedek", Passphrase: "yanlış-parola-123", Keep: 3}}
	if err := wrong.Fetch(context.Background(), "ornek.com", "20260101000000.tar.gz"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	none := &Remote{Store: r.Store, Dir: r.Dir, Cfg: Config{Prefix: "yedek", Keep: 3}}
	if err := none.Fetch(context.Background(), "ornek.com", "20260101000000.tar.gz"); err == nil || !strings.Contains(err.Error(), "parola") {
		t.Fatalf("missing passphrase must be explained: %v", err)
	}
	if err := r.Fetch(context.Background(), "ornek.com", "20260102000000.tar.gz"); err == nil {
		t.Fatal("missing object accepted")
	}
	if ents, _ := os.ReadDir(filepath.Join(r.Dir, "ornek.com")); len(ents) != 0 {
		t.Fatalf("failed fetch left files: %v", ents)
	}
}

func TestPruneKeepsNewest(t *testing.T) {
	r, m := setup(t, "")
	for _, n := range []string{"20260101000000", "20260102000000", "20260103000000", "20260104000000", "20260105000000"} {
		write(t, r, n+".tar.gz", n)
		if err := r.Upload(context.Background(), "ornek.com", n+".tar.gz"); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.objs) != 3 {
		t.Fatalf("want 3 kept, got %d: %v", len(m.objs), m.objs)
	}
	if _, ok := m.objs["yedek/ornek.com/20260101000000.tar.gz"]; ok {
		t.Fatal("oldest should be gone")
	}
	// other sites' and foreign objects are never touched
	m.objs["yedek/baska.com/20200101000000.tar.gz"] = []byte("x")
	m.objs["yedek/ornek.com/notes.txt"] = []byte("x")
	_ = r.Prune(context.Background(), "ornek.com")
	if _, ok := m.objs["yedek/baska.com/20200101000000.tar.gz"]; !ok {
		t.Fatal("pruned another site")
	}
	if _, ok := m.objs["yedek/ornek.com/notes.txt"]; !ok {
		t.Fatal("pruned a foreign object")
	}
}

func TestUploadErrorsSurface(t *testing.T) {
	r, m := setup(t, "")
	write(t, r, "20260101000000.tar.gz", "x")
	m.failPut = true
	if err := r.Upload(context.Background(), "ornek.com", "20260101000000.tar.gz"); err == nil {
		t.Fatal("expected error")
	}
	if err := r.Upload(context.Background(), "ornek.com", "../../etc/passwd"); err == nil {
		t.Fatal("bad name accepted")
	}
	if err := r.Upload(context.Background(), "ornek.com", "20260109000000.tar.gz"); err == nil {
		t.Fatal("missing local file accepted")
	}
}

func TestDeleteAndTest(t *testing.T) {
	r, m := setup(t, "")
	write(t, r, "20260101000000.tar.gz", "x")
	_ = r.Upload(context.Background(), "ornek.com", "20260101000000.tar.gz")
	if err := r.Delete(context.Background(), "ornek.com", "20260101000000.tar.gz"); err != nil || len(m.objs) != 0 {
		t.Fatalf("delete: %v %v", err, m.objs)
	}
	if err := r.Test(context.Background()); err != nil || len(m.objs) != 0 {
		t.Fatalf("test must clean up after itself: %v %v", err, m.objs)
	}
}

func TestConfigValidateAndStorage(t *testing.T) {
	ok := Config{Endpoint: "https://s3.example.com", Region: "auto", Bucket: "yedekler", AccessKey: "AKIAEXAMPLE1", SecretKey: "abcdefgh12345"}
	c := ok
	if err := c.Validate(); err != nil || c.Keep != 14 {
		t.Fatalf("valid config rejected: %v keep=%d", err, c.Keep)
	}
	for name, mod := range map[string]func(*Config){
		"bucket": func(c *Config) { c.Bucket = "../x" }, "bucket2": func(c *Config) { c.Bucket = "UPPER" },
		"region": func(c *Config) { c.Region = "a b" }, "endpoint": func(c *Config) { c.Endpoint = "http://evil.com" },
		"prefix": func(c *Config) { c.Prefix = "../up" }, "access": func(c *Config) { c.AccessKey = "a b" },
		"secret": func(c *Config) { c.SecretKey = "short" }, "pass": func(c *Config) { c.Passphrase = "kisa" }, "keep": func(c *Config) { c.Keep = 9999 },
	} {
		c := ok
		mod(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	p := filepath.Join(t.TempDir(), "etc", "remote.json")
	if err := Save(p, ok); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	dst, _ := os.Stat(filepath.Dir(p))
	if st.Mode().Perm() != 0o600 || dst.Mode().Perm() != 0o700 {
		t.Fatalf("config must be root-only: file %v dir %v", st.Mode().Perm(), dst.Mode().Perm())
	}
	got, found, err := Load(p)
	if err != nil || !found || got.SecretKey != ok.SecretKey {
		t.Fatalf("load: %v %v", err, found)
	}
	if _, found, _ := Load(filepath.Join(t.TempDir(), "yok.json")); found {
		t.Fatal("missing file reported as configured")
	}
}

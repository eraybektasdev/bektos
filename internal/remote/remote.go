// Package remote copies backup archives to S3-compatible object storage (optionally encrypted
// before upload) and brings them back for restores. It runs inside the privileged agent: the
// credentials live in a root-only file that the panel can set but never read back.
package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/crypt"
	"github.com/bektos/bektos/internal/s3"
	"github.com/bektos/bektos/internal/sites"
)

type Config struct {
	Endpoint   string `json:"endpoint"` // empty = AWS S3
	Region     string `json:"region"`
	Bucket     string `json:"bucket"`
	Prefix     string `json:"prefix"` // optional folder inside the bucket
	AccessKey  string `json:"access_key"`
	SecretKey  string `json:"secret_key"`
	Passphrase string `json:"passphrase,omitempty"` // non-empty = archives are encrypted before upload
	Keep       int    `json:"keep"`                 // newest N remote copies per site
}

var (
	bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe = regexp.MustCompile(`^[a-z0-9-]{1,30}$`)
	prefixRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,100}$`)
	keyRe    = regexp.MustCompile(`^[A-Za-z0-9/+=_.:@-]{4,200}$`)
)

func (c *Config) Validate() error {
	if err := s3.ValidateEndpoint(c.Endpoint); err != nil {
		return err
	}
	if !bucketRe.MatchString(c.Bucket) {
		return errors.New("geçersiz kova (bucket) adı")
	}
	if !regionRe.MatchString(c.Region) {
		return errors.New("geçersiz bölge (region)")
	}
	c.Prefix = strings.Trim(c.Prefix, "/")
	if !prefixRe.MatchString(c.Prefix) || strings.Contains(c.Prefix, "..") || strings.Contains(c.Prefix, "//") {
		return errors.New("geçersiz klasör öneki")
	}
	if !keyRe.MatchString(c.AccessKey) || len(c.SecretKey) < 8 || len(c.SecretKey) > 200 || strings.ContainsAny(c.SecretKey, " \t\r\n") {
		return errors.New("erişim anahtarı veya gizli anahtar geçersiz")
	}
	if c.Passphrase != "" && len(c.Passphrase) < 10 {
		return errors.New("şifreleme parolası en az 10 karakter olmalı")
	}
	if c.Keep == 0 {
		c.Keep = 14
	}
	if c.Keep < 1 || c.Keep > 365 {
		return errors.New("saklama sayısı 1-365 olmalı")
	}
	return nil
}

func (c Config) S3() s3.Config {
	return s3.Config{Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, AccessKey: c.AccessKey, SecretKey: c.SecretKey}
}

// Save writes the config root-only (0600, in a 0700 directory).
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load returns the saved config; ok=false when remote backup is not configured.
func Load(path string) (c Config, ok bool, err error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, false, err
	}
	return c, true, nil
}

// ObjectStore is what the package needs from an S3 client (a fake in tests).
type ObjectStore interface {
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) ([]s3.Object, error)
}

type Remote struct {
	Store ObjectStore
	Cfg   Config
	Dir   string // local backup root: Dir/<domain>/<name>
	// Progress, when set, is called whenever data moves (a chunk of the archive read for encryption or upload, or a
	// chunk downloaded). The caller turns it into an activity-based deadline: a transfer that keeps moving is never cut
	// by a fixed ceiling, one that stops is.
	Progress func()
}

func (r *Remote) tick() {
	if r.Progress != nil {
		r.Progress()
	}
}

// tickReader reports every read to fn.
type tickReader struct {
	io.Reader
	fn func()
}

func (t tickReader) Read(p []byte) (int, error) {
	n, err := t.Reader.Read(p)
	if n > 0 {
		t.fn()
	}
	return n, err
}

// tickFile is a file whose reads (sequential and positional: the multipart upload re-reads parts with ReadAt) are reported.
type tickFile struct {
	*os.File
	fn func()
}

func (t tickFile) Read(p []byte) (int, error) {
	n, err := t.File.Read(p)
	if n > 0 {
		t.fn()
	}
	return n, err
}

func (t tickFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := t.File.ReadAt(p, off)
	if n > 0 {
		t.fn()
	}
	return n, err
}

func (r *Remote) prefix(domain string) string {
	p := domain + "/"
	if r.Cfg.Prefix != "" {
		p = r.Cfg.Prefix + "/" + p
	}
	return p
}

func (r *Remote) key(domain, name string) string {
	k := r.prefix(domain) + name
	if r.Cfg.Passphrase != "" {
		k += ".enc"
	}
	return k
}

func (r *Remote) local(domain, name string) string { return filepath.Join(r.Dir, domain, name) }

// Upload sends one local archive, then prunes old remote copies. The local file is not touched.
func (r *Remote) Upload(ctx context.Context, domain, name string) error {
	if !sites.ValidBackupName(name) {
		return errors.New("geçersiz yedek adı")
	}
	src := r.local(domain, name)
	path := src
	if r.Cfg.Passphrase != "" {
		path = filepath.Join(r.Dir, domain, ".upload-"+name+".enc")
		defer os.Remove(path)
		if err := encryptFile(src, path, r.Cfg.Passphrase, r.tick); err != nil {
			return fmt.Errorf("şifrelenemedi: %w", err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := r.Store.Put(ctx, r.key(domain, name), tickFile{File: f, fn: r.tick}, st.Size()); err != nil {
		return fmt.Errorf("yüklenemedi: %w", err)
	}
	r.tick() // the upload may have ended with a long wait for the depot's answer; the listing and pruning below start fresh
	return r.Prune(ctx, domain)
}

func encryptFile(src, dst, pass string, tick func()) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	var in io.Reader = f
	if tick != nil {
		in = tickReader{Reader: f, fn: tick}
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := crypt.Encrypt(out, in, pass); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

type Entry struct {
	Name string
	Size int64
}

func nameOf(key, prefix string) (string, bool) {
	n := strings.TrimSuffix(strings.TrimPrefix(key, prefix), ".enc")
	return n, sites.ValidBackupName(n)
}

// List returns the remote copies of a site, newest first.
func (r *Remote) List(ctx context.Context, domain string) ([]Entry, error) {
	objs, err := r.Store.List(ctx, r.prefix(domain))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Entry
	for _, o := range objs {
		if n, ok := nameOf(o.Key, r.prefix(domain)); ok && !seen[n] {
			seen[n] = true
			out = append(out, Entry{Name: n, Size: o.Size})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Prune keeps the newest Cfg.Keep remote copies.
func (r *Remote) Prune(ctx context.Context, domain string) error {
	l, err := r.List(ctx, domain)
	if err != nil {
		return err
	}
	for i := r.Cfg.Keep; i < len(l); i++ {
		if err := r.Delete(ctx, domain, l[i].Name); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a remote copy (either encrypted or plain).
func (r *Remote) Delete(ctx context.Context, domain, name string) error {
	if !sites.ValidBackupName(name) {
		return errors.New("geçersiz yedek adı")
	}
	k := r.prefix(domain) + name
	for _, key := range []string{k, k + ".enc"} {
		if err := r.Store.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// Fetch downloads (and, if needed, decrypts) a remote copy into the local backup directory.
// Nothing partial is left behind on failure. With a passphrase set only the encrypted (.enc) object is accepted:
// a plain object under the same name could have been put there by anyone with write access to the bucket, and
// the archive is unpacked and its database dump loaded by the root agent.
func (r *Remote) Fetch(ctx context.Context, domain, name string) error {
	if !sites.ValidBackupName(name) {
		return errors.New("geçersiz yedek adı")
	}
	dir := filepath.Join(r.Dir, domain)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var rc io.ReadCloser
	var size int64
	var err error
	encrypted := false
	k := r.prefix(domain) + name
	if r.Cfg.Passphrase != "" {
		if rc, size, err = r.Store.Get(ctx, k+".enc"); err != nil {
			if prc, _, perr := r.Store.Get(ctx, k); perr == nil {
				prc.Close()
				return errors.New("uzak depoda bu yedeğin yalnız şifresiz kopyası var; şifreleme parolası ayarlıyken şifresiz yedek kabul edilmez")
			}
			return fmt.Errorf("uzak yedek indirilemedi: %w", err)
		}
		encrypted = true
	} else if rc, size, err = r.Store.Get(ctx, k); err != nil {
		if rc, size, err = r.Store.Get(ctx, k+".enc"); err != nil {
			return fmt.Errorf("uzak yedek indirilemedi: %w", err)
		}
		encrypted = true
	}
	defer rc.Close()
	var body io.Reader = rc
	if r.Progress != nil {
		body = tickReader{Reader: rc, fn: r.Progress}
	}
	// a fresh name per call (O_EXCL): two requests fetching the same archive never write into one file
	out, err := os.CreateTemp(dir, ".fetch-"+name+".*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	if err := out.Chmod(0o600); err != nil {
		out.Close()
		return err
	}
	if encrypted {
		if r.Cfg.Passphrase == "" {
			out.Close()
			return errors.New("yedek şifreli ama şifreleme parolası ayarlı değil")
		}
		err = crypt.Decrypt(out, body, r.Cfg.Passphrase)
	} else {
		var n int64
		n, err = io.Copy(out, body)
		if err == nil && size > 0 && n != size { // a cut-off body must not become a "valid" local archive
			err = fmt.Errorf("eksik indirme (%d / %d bayt)", n, size)
		}
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("uzak yedek açılamadı: %w", err)
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// Test proves the credentials work end to end: write, read back, delete a small object.
func (r *Remote) Test(ctx context.Context) error {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	key := ".bektos-test-" + hex.EncodeToString(b)
	if r.Cfg.Prefix != "" {
		key = r.Cfg.Prefix + "/" + key
	}
	payload := "bektos " + time.Now().UTC().Format(time.RFC3339)
	if err := r.Store.Put(ctx, key, strings.NewReader(payload), int64(len(payload))); err != nil {
		return fmt.Errorf("yazılamadı: %w", err)
	}
	rc, _, err := r.Store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("okunamadı: %w", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != payload {
		return errors.New("geri okunan veri farklı")
	}
	if err := r.Store.Delete(ctx, key); err != nil {
		return fmt.Errorf("silinemedi (silme izni gerekir): %w", err)
	}
	return nil
}

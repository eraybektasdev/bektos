package agent

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Files performs one file-manager operation inside a WordPress site's web root.
//
// Safety model: every command runs as the site's own unprivileged user (runuser), so the OS
// confines it exactly as it confines the site's PHP code; paths are cleaned, resolved with
// realpath and must stay inside the web root; wp-config.php (database password) is never
// readable or writable through here. No shell is involved.
func (l *Linux) Files(domain string, op sites.FileOp) (res sites.FileResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e != nil || (k != "wordpress" && k != "static") {
		return res, fmt.Errorf("dosya yöneticisi yalnızca WordPress ve statik siteler için")
	}
	u := func(stdin, name string, args ...string) (string, error) {
		return l.H.Run(ctx, stdin, "runuser", append([]string{"-u", id, "--", name}, args...)...)
	}
	rootReal, err := u("", "realpath", "-e", "--", home+"/public")
	if err != nil || rootReal == "" {
		return res, fmt.Errorf("site dizini bulunamadı")
	}
	protected := rootReal + "/wp-config.php"

	// abs turns a user path into an absolute path inside the root. follow=true resolves the
	// final component too (reading through a symlink); otherwise only the parent is resolved
	// so delete/rename act on the link itself, never on what it points to.
	abs := func(p string, follow bool) (string, error) {
		if strings.ContainsRune(p, 0) || len(p) > 1024 {
			return "", fmt.Errorf("geçersiz yol")
		}
		c := path.Clean("/" + p)
		full := rootReal + c
		if c == "/" {
			full = rootReal
		}
		var out string
		if follow {
			o, e := u("", "realpath", "-e", "--", full)
			if e != nil {
				return "", fmt.Errorf("bulunamadı: %s", c)
			}
			out = o
		} else {
			par, e := u("", "realpath", "-e", "--", path.Dir(full))
			if e != nil {
				return "", fmt.Errorf("üst klasör bulunamadı")
			}
			out = path.Join(par, path.Base(full))
			if c == "/" {
				out = rootReal
			}
		}
		if out != rootReal && !strings.HasPrefix(out, rootReal+"/") {
			return "", fmt.Errorf("site klasörünün dışına çıkılamaz")
		}
		if out == protected {
			return "", fmt.Errorf("wp-config.php panelden okunamaz/değiştirilemez (veritabanı parolası içerir)")
		}
		return out, nil
	}

	switch op.Op {
	case "list":
		dir, e := abs(op.Path, true)
		if e != nil {
			return res, e
		}
		out, e := u("", "find", dir, "-maxdepth", "1", "-mindepth", "1", "-printf", `%y\t%s\t%T@\t%m\t%f\0`)
		if e != nil {
			return res, fmt.Errorf("klasör okunamadı: %w", e)
		}
		for _, rec := range strings.Split(out, "\x00") {
			f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\t", 5)
			if len(f) != 5 || f[4] == "" || dir+"/"+f[4] == protected {
				continue
			}
			t := map[string]string{"d": "dir", "f": "file", "l": "link"}[f[0]]
			if t == "" {
				t = "other"
			}
			size, _ := strconv.ParseInt(f[1], 10, 64)
			mt, _ := strconv.ParseFloat(f[2], 64)
			res.Entries = append(res.Entries, sites.FileEntry{Name: f[4], Type: t, Size: size, ModTime: int64(mt), Mode: f[3]})
		}
		sort.Slice(res.Entries, func(i, j int) bool {
			a, b := res.Entries[i], res.Entries[j]
			if (a.Type == "dir") != (b.Type == "dir") {
				return a.Type == "dir"
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		})
		return res, nil

	case "read":
		f, e := abs(op.Path, true)
		if e != nil {
			return res, e
		}
		st, e := u("", "stat", "-c", "%F|%s", "--", f)
		if e != nil {
			return res, e
		}
		kind, sz, _ := strings.Cut(st, "|")
		size, _ := strconv.ParseInt(sz, 10, 64)
		if !strings.HasPrefix(kind, "regular") {
			return res, fmt.Errorf("bu bir dosya değil")
		}
		if size > sites.MaxFileBytes {
			return res, fmt.Errorf("dosya çok büyük (en fazla %d MB)", sites.MaxFileBytes>>20)
		}
		out, e := u("", "base64", "-w0", "--", f)
		if e != nil {
			return res, e
		}
		data, e := decodeB64(out)
		if e != nil {
			return res, e
		}
		return sites.FileResult{Data: data, Size: size}, nil

	case "write":
		if len(op.Data) > sites.MaxFileBytes {
			return res, fmt.Errorf("dosya çok büyük (en fazla %d MB)", sites.MaxFileBytes>>20)
		}
		f, e := abs(op.Path, true)
		if e != nil { // does not exist yet: resolve the parent and create inside it
			if f, e = abs(op.Path, false); e != nil {
				return res, e
			}
			if f == rootReal {
				return res, fmt.Errorf("geçersiz dosya adı")
			}
		} else if st, _ := u("", "stat", "-c", "%F", "--", f); strings.HasPrefix(st, "directory") {
			return res, fmt.Errorf("bu bir klasör")
		}
		tmp := f + ".bektos-new"
		if _, e := u(string(op.Data), "dd", "of="+tmp, "status=none"); e != nil {
			_, _ = u("", "rm", "-f", "--", tmp)
			return res, fmt.Errorf("yazılamadı: %w", e)
		}
		_, _ = u("", "chmod", "--reference="+f, "--", tmp) // keep the old mode when replacing (best effort)
		if _, e := u("", "mv", "-f", "--", tmp, f); e != nil {
			_, _ = u("", "rm", "-f", "--", tmp)
			return res, e
		}
		return res, nil

	case "mkdir":
		f, e := abs(op.Path, false)
		if e != nil {
			return res, e
		}
		if f == rootReal {
			return res, fmt.Errorf("geçersiz klasör adı")
		}
		_, e = u("", "mkdir", "--", f)
		return res, e

	case "rename":
		from, e := abs(op.Path, false)
		if e != nil {
			return res, e
		}
		to, e := abs(op.To, false)
		if e != nil {
			return res, e
		}
		if from == rootReal || to == rootReal {
			return res, fmt.Errorf("site klasörünün kendisi taşınamaz")
		}
		if strings.HasPrefix(to+"/", from+"/") {
			return res, fmt.Errorf("bir klasör kendi içine taşınamaz")
		}
		if _, e := u("", "test", "-e", to); e == nil {
			return res, fmt.Errorf("hedef zaten var")
		}
		_, e = u("", "mv", "-n", "--", from, to)
		return res, e

	case "delete":
		f, e := abs(op.Path, false)
		if e != nil {
			return res, e
		}
		if f == rootReal {
			return res, fmt.Errorf("site klasörünün kendisi silinemez")
		}
		_, e = u("", "rm", "-rf", "--", f)
		return res, e
	}
	return res, fmt.Errorf("bilinmeyen dosya işlemi")
}

func decodeB64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimSpace(s))
}

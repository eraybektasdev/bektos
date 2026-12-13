package agent

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// The file manager's permission, archive and trash operations. They share the safety model of Files: every command
// runs as the site's own user, every path went through abs() (inside the root, symlinks resolved), no shell.

type (
	absFn  func(p string, follow bool) (string, error)
	userFn func(stdin, name string, args ...string) (string, error)
	// userLinesFn runs a command as the site user and streams its output line by line (no size cap).
	userLinesFn func(name string, args []string, fn func(line string) error) error
)

func statKind(u userFn, f string) (dir bool, kind string) {
	st, _ := u("", "stat", "-c", "%F", "--", f)
	switch {
	case strings.HasPrefix(st, "directory"):
		return true, "d"
	case strings.Contains(st, "symbolic"):
		return false, "l"
	}
	return false, "f"
}

// filesChmod changes the permission bits of one item (or, recursively, of everything under a folder).
func (l *Linux) filesChmod(op sites.FileOp, abs absFn, u userFn, rootReal, protected string) (res sites.FileResult, err error) {
	f, e := abs(op.Path, true) // chmod follows links: only a target inside the root is acceptable
	if e != nil {
		return res, e
	}
	if f == rootReal {
		return res, fmt.Errorf("site klasörünün kendi izni değiştirilemez")
	}
	isDir, _ := statKind(u, f)
	if !op.Recursive {
		mode, e := sites.ValidateChmod(op.Mode, isDir)
		if e != nil {
			return res, e
		}
		_, e = u("", "chmod", mode, "--", f)
		return res, e
	}
	if !isDir {
		return res, fmt.Errorf("alt öğelere uygulama yalnızca klasörde yapılır")
	}
	fm, e := sites.ValidateChmod(op.Mode, false)
	if e != nil {
		return res, fmt.Errorf("dosya izni: %w", e)
	}
	dm, e := sites.ValidateChmod(op.DirMode, true)
	if e != nil {
		return res, fmt.Errorf("klasör izni: %w", e)
	}
	// find never follows links here, so nothing outside the folder is touched; the protected file is skipped.
	if _, e := u("", "find", f, "-type", "f", "!", "-path", protected, "-exec", "chmod", fm, "{}", "+"); e != nil {
		return res, e
	}
	_, e = u("", "find", f, "-type", "d", "-exec", "chmod", dm, "{}", "+")
	return res, e
}

func zipName(s string) error {
	b := path.Base(s)
	if len(b) < 5 || !strings.HasSuffix(strings.ToLower(b), ".zip") {
		return fmt.Errorf("arşiv adı .zip ile bitmeli")
	}
	if strings.ContainsAny(b, "\n\r") {
		return fmt.Errorf("geçersiz arşiv adı")
	}
	return nil
}

// filesZip packs items into a new .zip inside the root. Links are stored as links (never followed), the protected
// file is excluded, the archive is written beside its final name and moved into place.
func (l *Linux) filesZip(op sites.FileOp, abs absFn, u userFn, rootReal, protected string) (res sites.FileResult, err error) {
	if len(op.Paths) == 0 || len(op.Paths) > sites.MaxZipPaths {
		return res, fmt.Errorf("sıkıştırılacak öğe sayısı 1-%d olmalı", sites.MaxZipPaths)
	}
	if err = zipName(op.To); err != nil {
		return res, err
	}
	if strings.ContainsAny(path.Base(op.To), "*?[]") {
		return res, fmt.Errorf("arşiv adı * ? [ ] karakterlerini içeremez")
	}
	if _, e := u("", "test", "-x", "/usr/bin/zip"); e != nil {
		return res, fmt.Errorf("sunucuda zip kurulu değil: apt install zip unzip")
	}
	dest, e := abs(op.To, false)
	if e != nil {
		return res, e
	}
	if dest == rootReal {
		return res, fmt.Errorf("geçersiz arşiv adı")
	}
	if _, e := u("", "test", "-e", dest); e == nil {
		return res, fmt.Errorf("bu adla bir dosya zaten var: %s", path.Base(dest))
	}
	var names, abss []string
	seen := map[string]bool{}
	for _, p := range op.Paths {
		f, e := abs(p, false)
		if e != nil {
			return res, e
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		abss = append(abss, f)
		if f == rootReal {
			names = append(names, ".")
		} else {
			names = append(names, "./"+strings.TrimPrefix(f, rootReal+"/")) // "./" so a name starting with "-" is never an option
		}
	}
	if out, e := u("", "du", append([]string{"-sbc", "--"}, abss...)...); e == nil || out != "" {
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if f := strings.Fields(lines[len(lines)-1]); len(f) > 0 {
			if n, pe := strconv.ParseInt(f[0], 10, 64); pe == nil && n > sites.MaxZipBytes {
				return res, fmt.Errorf("seçilen öğeler çok büyük (en fazla %d MB sıkıştırılabilir)", sites.MaxZipBytes>>20)
			}
		}
	}
	// Rastgele ad: Info-ZIP var olan arşive girdi EKLER; önceki bir işlemden (zaman aşımı, ajan yeniden
	// başlaması) kalan sabit adlı yarım arşiv yeni içerikle karışırdı, eşzamanlı iki işlem de çakışırdı.
	suffix, err := randHex(4)
	if err != nil {
		return res, err
	}
	tmp := dest + "." + suffix + ".bektos-new"
	args := []string{"-C", rootReal, "zip", "-r", "-q", "-y", "-X", tmp}
	args = append(args, names...)
	args = append(args, "-x", strings.TrimPrefix(tmp, rootReal+"/")) // never pack the archive into itself
	if protected != "" && strings.HasPrefix(protected, rootReal+"/") {
		args = append(args, strings.TrimPrefix(protected, rootReal+"/"))
	}
	if _, e := u("", "env", args...); e != nil {
		_, _ = u("", "rm", "-f", "--", tmp)
		return res, fmt.Errorf("sıkıştırılamadı: %s", shortErr(e))
	}
	if _, e := u("", "mv", "-n", "--", tmp, dest); e != nil {
		_, _ = u("", "rm", "-f", "--", tmp)
		return res, e
	}
	res.Count = len(names)
	return res, nil
}

var (
	zipinfoTotalRe = regexp.MustCompile(`(\d+) files?, (\d+) bytes uncompressed`)
	zipinfoLinkRe  = regexp.MustCompile(`(?m)^l[rwxsStT-]{9}`)
)

// zipEntryOK reports whether an archive entry name stays inside the extraction folder. unzip also strips these, but
// an archive that tries is refused as a whole rather than half-extracted.
func zipEntryOK(n string) bool {
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsAny(n, "\\\x00") || len(n) > 4096 {
		return false
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// filesUnzip extracts a .zip that is already in the root. Refused: archives with links (a link could point outside
// and later entries write through it), path tricks, absurd sizes. Existing files are kept unless Overwrite is set.
func (l *Linux) filesUnzip(op sites.FileOp, abs absFn, u userFn, ul userLinesFn, rootReal, protected string) (res sites.FileResult, err error) {
	z, e := abs(op.Path, true)
	if e != nil {
		return res, e
	}
	if err = zipName(z); err != nil {
		return res, fmt.Errorf("yalnızca .zip arşivleri açılır")
	}
	if st, _ := u("", "stat", "-c", "%F", "--", z); !strings.HasPrefix(st, "regular") {
		return res, fmt.Errorf("bu bir dosya değil")
	}
	for _, b := range []string{"/usr/bin/unzip", "/usr/bin/zipinfo"} {
		if _, e := u("", "test", "-x", b); e != nil {
			return res, fmt.Errorf("sunucuda unzip kurulu değil: apt install zip unzip")
		}
	}
	dest := path.Dir(z)
	if op.To != "" {
		if d, e := abs(op.To, true); e == nil {
			dest = d
		} else {
			d, e2 := abs(op.To, false)
			if e2 != nil {
				return res, e2
			}
			if d == rootReal {
				return res, e
			}
			if _, e3 := u("", "mkdir", "--", d); e3 != nil {
				return res, fmt.Errorf("hedef klasör oluşturulamadı: %s", shortErr(e3))
			}
			dest = d
		}
	}
	if isDir, _ := statKind(u, dest); !isDir {
		return res, fmt.Errorf("hedef bir klasör olmalı")
	}
	// Both listings are streamed: Host.Run keeps only the first MiB of an output, and an archive may hold up to
	// MaxUnzipFiles entries (several MiB of listing), so a link entry or a bad path in the middle must not be able to hide.
	var (
		count    int
		size     int64
		haveInfo bool
		hasLink  bool
	)
	_ = ul("zipinfo", []string{"--", z}, func(line string) error {
		if zipinfoLinkRe.MatchString(line) {
			hasLink = true
		}
		if m := zipinfoTotalRe.FindStringSubmatch(line); m != nil {
			count, _ = strconv.Atoi(m[1])
			size, _ = strconv.ParseInt(m[2], 10, 64)
			haveInfo = true
		}
		return nil
	})
	if !haveInfo {
		return res, fmt.Errorf("arşiv okunamadı (bozuk ya da zip değil)")
	}
	if count > sites.MaxUnzipFiles || size > sites.MaxUnzipBytes {
		return res, fmt.Errorf("arşiv çok büyük (en fazla %d dosya, %d GB açılmış boyut)", sites.MaxUnzipFiles, sites.MaxUnzipBytes>>30)
	}
	if hasLink {
		return res, fmt.Errorf("arşivde sembolik bağlantı var; güvenlik için açılmaz")
	}
	topLevelProtected := false
	var badName error
	if e := ul("zipinfo", []string{"-1", "--", z}, func(n string) error {
		n = strings.TrimRight(n, "\r")
		if n == "" {
			return nil
		}
		if !zipEntryOK(n) {
			badName = fmt.Errorf("arşivde geçersiz yol var; açılmaz: %q", clipStr(n, 80))
			return badName
		}
		if path.Clean(n) == "wp-config.php" {
			topLevelProtected = true
		}
		return nil
	}); badName != nil {
		return res, badName
	} else if e != nil {
		return res, fmt.Errorf("arşiv içeriği denetlenemedi: %s", shortErr(e))
	}
	args := []string{"-q", "-n", "-d", dest, z}
	if op.Overwrite {
		args[1] = "-o"
	}
	if topLevelProtected && dest == rootReal && strings.HasPrefix(protected, rootReal+"/") {
		args = append(args, "-x", "wp-config.php")
	}
	if _, e := u("", "unzip", args...); e != nil {
		return res, fmt.Errorf("arşiv açılamadı: %s", shortErr(e))
	}
	// permissions come from the archive: take the "everyone may write" bit away from whatever it created
	_, _ = u("", "find", dest, "!", "-type", "l", "-perm", "-002", "-exec", "chmod", "o-w", "{}", "+")
	res.Count = count
	return res, nil
}

func clipStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// filesTrash implements the trash: items move to <site>/.trash/<id>/item (outside the web root, same disk, so a move
// is instant), with a one-line .meta (type|original path). Items older than TrashKeepDays are removed on the way.
func (l *Linux) filesTrash(op sites.FileOp, abs absFn, u userFn, rootReal, trashDir string) (res sites.FileResult, err error) {
	hasDir := func() bool { _, e := u("", "test", "-d", trashDir); return e == nil }
	expire := func() {
		if hasDir() {
			_, _ = u("", "find", trashDir, "-mindepth", "1", "-maxdepth", "1", "-type", "d", "-mtime", "+"+strconv.Itoa(sites.TrashKeepDays), "-exec", "rm", "-rf", "--", "{}", "+")
		}
	}
	switch op.Op {
	case "trash":
		f, e := abs(op.Path, false)
		if e != nil {
			return res, e
		}
		if f == rootReal {
			return res, fmt.Errorf("site klasörünün kendisi çöp kutusuna taşınamaz")
		}
		rel := "/" + strings.TrimPrefix(f, rootReal+"/")
		if strings.ContainsAny(rel, "\n\r") {
			return res, fmt.Errorf("ad satır sonu içeremez")
		}
		if _, e := u("", "install", "-d", "-m", "0700", "--", trashDir); e != nil {
			return res, fmt.Errorf("çöp kutusu oluşturulamadı: %s", shortErr(e))
		}
		expire()
		if out, _ := u("", "find", trashDir, "-mindepth", "1", "-maxdepth", "1", "-type", "d", "-printf", "x"); len(out) >= sites.MaxTrashEntries {
			return res, fmt.Errorf("çöp kutusu dolu (%d öğe): önce boşaltın ya da kalıcı silin", sites.MaxTrashEntries)
		}
		_, typ := statKind(u, f)
		suffix, e := randHex(4)
		if e != nil {
			return res, e
		}
		id := strconv.FormatInt(time.Now().Unix(), 10) + "-" + suffix
		dir := trashDir + "/" + id
		if _, e := u("", "mkdir", "-m", "0700", "--", dir); e != nil {
			return res, e
		}
		if _, e := u(typ+"|"+rel+"\n", "dd", "of="+dir+"/.meta", "status=none"); e != nil {
			_, _ = u("", "rm", "-rf", "--", dir)
			return res, fmt.Errorf("çöp kutusuna yazılamadı: %s", shortErr(e))
		}
		if _, e := u("", "mv", "-n", "--", f, dir+"/item"); e != nil {
			_, _ = u("", "rm", "-rf", "--", dir)
			return res, e
		}
		res.Note = id
		return res, nil

	case "trash_list":
		expire()
		if !hasDir() {
			return res, nil
		}
		metas, _ := u("", "find", trashDir, "-mindepth", "2", "-maxdepth", "2", "-name", ".meta", "-exec", "grep", "-H", "-m1", "-e", "", "--", "{}", "+")
		sizes := map[string]int64{}
		if out, _ := u("", "du", "-k", "-d", "1", "--", trashDir); out != "" {
			for _, line := range strings.Split(out, "\n") {
				kb, p, ok := strings.Cut(strings.TrimSpace(line), "\t")
				if !ok || !strings.HasPrefix(p, trashDir+"/") {
					continue
				}
				if n, e := strconv.ParseInt(kb, 10, 64); e == nil {
					sizes[strings.TrimPrefix(p, trashDir+"/")] = n * 1024
				}
			}
		}
		for _, line := range strings.Split(metas, "\n") {
			rest, ok := strings.CutPrefix(line, trashDir+"/")
			if !ok {
				continue
			}
			id, tail, ok := strings.Cut(rest, "/.meta:")
			if !ok || !sites.ValidTrashID(id) {
				continue
			}
			typ, orig, ok := strings.Cut(tail, "|")
			if !ok || !strings.HasPrefix(orig, "/") {
				continue
			}
			t := map[string]string{"d": "dir", "f": "file", "l": "link"}[typ]
			if t == "" {
				t = "file"
			}
			ts, _, _ := strings.Cut(id, "-")
			at, _ := strconv.ParseInt(ts, 10, 64)
			res.Trash = append(res.Trash, sites.TrashEntry{ID: id, Path: orig, Type: t, Size: sizes[id], At: at})
		}
		sort.Slice(res.Trash, func(i, j int) bool { return res.Trash[i].At > res.Trash[j].At })
		return res, nil

	case "trash_restore":
		if !sites.ValidTrashID(op.ID) {
			return res, fmt.Errorf("geçersiz çöp kutusu kimliği")
		}
		dir := trashDir + "/" + op.ID
		meta, e := u("", "cat", "--", dir+"/.meta")
		if e != nil {
			return res, fmt.Errorf("çöp kutusunda böyle bir öğe yok")
		}
		_, orig, ok := strings.Cut(strings.TrimSuffix(meta, "\n"), "|")
		if !ok || !strings.HasPrefix(orig, "/") {
			return res, fmt.Errorf("çöp kutusu kaydı bozuk")
		}
		target := orig
		if op.To != "" {
			target = op.To
		}
		to, e := abs(target, false)
		if e != nil {
			return res, fmt.Errorf("geri yüklenecek konum kullanılamıyor (%s): başka bir konum yazın", e)
		}
		if to == rootReal {
			return res, fmt.Errorf("geçersiz hedef")
		}
		for _, t := range []string{"-e", "-L"} {
			if _, e := u("", "test", t, to); e == nil {
				return res, fmt.Errorf("hedefte aynı adlı bir öğe zaten var (%s): başka bir konum yazın", "/"+strings.TrimPrefix(to, rootReal+"/"))
			}
		}
		if _, e := u("", "mv", "-n", "--", dir+"/item", to); e != nil {
			return res, e
		}
		_, _ = u("", "rm", "-rf", "--", dir)
		res.Note = "/" + strings.TrimPrefix(to, rootReal+"/")
		return res, nil

	case "trash_purge":
		if !sites.ValidTrashID(op.ID) {
			return res, fmt.Errorf("geçersiz çöp kutusu kimliği")
		}
		_, e := u("", "rm", "-rf", "--", trashDir+"/"+op.ID)
		return res, e

	case "trash_empty":
		if !hasDir() {
			return res, nil
		}
		_, e := u("", "find", trashDir, "-mindepth", "1", "-maxdepth", "1", "-exec", "rm", "-rf", "--", "{}", "+")
		return res, e
	}
	return res, fmt.Errorf("bilinmeyen dosya işlemi")
}

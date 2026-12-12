package agent

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// fxHost adds what the permission/archive/trash operations read: stat kinds, zipinfo/du/find output.
type fxHost struct {
	*fsHost
	kinds   map[string]string // path -> `stat -c %F` answer
	zipinfo string
	names   string
	du      string
	metas   string // find ... .meta answer
	sizes   string // du -k -d 1 answer
	trashN  int    // entries counted in the trash
	catMeta map[string]string
}

func (f *fxHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "runuser" && len(args) > 3 {
		cmd, rest := args[3], args[4:]
		full := "runuser " + strings.Join(args, " ")
		switch cmd {
		case "stat":
			if len(rest) == 4 && rest[1] == "%F" {
				f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
				f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
				if k, ok := f.kinds[rest[3]]; ok {
					return k, nil
				}
				return "regular file", nil
			}
		case "zipinfo":
			f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
			f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
			if rest[0] == "-1" {
				return f.names, nil
			}
			return f.zipinfo, nil
		case "du":
			f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
			f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
			if rest[0] == "-k" {
				return f.sizes, nil
			}
			return f.du, nil
		case "find":
			if strings.Contains(full, "-name .meta") {
				f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
				f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
				return f.metas, nil
			}
			if strings.Contains(full, "-printf x") {
				f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
				f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
				return strings.Repeat("x", f.trashN), nil
			}
			if strings.Contains(full, "-exec") {
				f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
				f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
				return "", nil
			}
		case "cat":
			f.bkHost.fakeHost.cmds = append(f.bkHost.fakeHost.cmds, full)
			f.bkHost.fakeHost.stdins = append(f.bkHost.fakeHost.stdins, stdin)
			if v, ok := f.catMeta[rest[len(rest)-1]]; ok {
				return v, nil
			}
			return "", errNo
		}
	}
	return f.fsHost.Run(ctx, stdin, name, args...)
}

func newFX() *fxHost {
	h := &fxHost{fsHost: newFS(), kinds: map[string]string{}, catMeta: map[string]string{}}
	h.exists["/usr/bin/zip"], h.exists["/usr/bin/unzip"], h.exists["/usr/bin/zipinfo"] = true, true, true
	return h
}

func fileErr(t *testing.T, l *Linux, op sites.FileOp, want string) {
	t.Helper()
	_, err := l.Files("ornek.com", op)
	if err == nil || (want != "" && !strings.Contains(err.Error(), want)) {
		t.Errorf("%+v: beklenen hata %q, gelen %v", op, want, err)
	}
}

func TestFilesChmod(t *testing.T) {
	h := newFX()
	l := &Linux{H: h}
	h.kinds[root+"/d"] = "directory"
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "chmod", Path: "/a.txt", Mode: "640"}); err != nil || !h.has("chmod 640 -- "+root+"/a.txt") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "chmod", Path: "/d", Mode: "0750"}); err != nil || !h.has("chmod 750 -- "+root+"/d") {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"777", "666", "646", "4755", "1777", "abc", "", "64", "0777"} {
		fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/a.txt", Mode: bad}, "")
	}
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/a.txt", Mode: "444"}, "sahip izni")       // owner cannot write its own file
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/d", Mode: "644"}, "sahip izni 7")         // a folder needs search for its owner
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/", Mode: "755"}, "site klasörünün kendi") // the root itself
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/wp-config.php", Mode: "600"}, "wp-config")
	h.links[root+"/evil"] = "/etc/passwd"
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/evil", Mode: "644"}, "") // a link to outside must not change the target
	if h.has("chmod 644 -- /etc/passwd") {
		t.Fatal("chmod reached outside the root")
	}
	// recursive: files and folders get their own modes, the protected file is skipped, only folders accepted
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "chmod", Path: "/d", Mode: "644", DirMode: "755", Recursive: true}); err != nil {
		t.Fatal(err)
	}
	if !h.has("find "+root+"/d -type f ! -path "+root+"/wp-config.php -exec chmod 644 {} +") || !h.has("find "+root+"/d -type d -exec chmod 755 {} +") {
		t.Fatalf("%v", h.cmds)
	}
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/a.txt", Mode: "644", DirMode: "755", Recursive: true}, "klasörde")
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/d", Mode: "644", DirMode: "777", Recursive: true}, "klasör izni")
	fileErr(t, l, sites.FileOp{Op: "chmod", Path: "/d", Mode: "666", DirMode: "755", Recursive: true}, "dosya izni")
}

func TestFilesZip(t *testing.T) {
	h := newFX()
	l := &Linux{H: h}
	h.du = "100\t" + root + "/a\n50\t" + root + "/-b\n150\ttotal"
	res, err := l.Files("ornek.com", sites.FileOp{Op: "zip", Paths: []string{"/a", "/-b", "/a"}, To: "/yedek.zip"})
	if err != nil || res.Count != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	tmp := zipTmp(t, h, "yedek.zip")
	// a name that starts with "-" is made safe with "./"; the archive is not packed into itself; wp-config.php is excluded
	want := "env -C " + root + " zip -r -q -y -X " + tmp + " ./a ./-b -x " + strings.TrimPrefix(tmp, root+"/") + " wp-config.php"
	if !h.has(want) || !h.has("mv -n -- "+tmp+" "+root+"/yedek.zip") {
		t.Fatalf("%v", h.cmds)
	}
	// the whole site
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "zip", Paths: []string{"/"}, To: "/tum.zip"}); err != nil || !h.has("zip -r -q -y -X "+zipTmp(t, h, "tum.zip")+" . -x") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/yedek.tar"}, ".zip")
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/x*.zip"}, "karakter")
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: nil, To: "/x.zip"}, "öğe sayısı")
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: make([]string, sites.MaxZipPaths+1), To: "/x.zip"}, "öğe sayısı")
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/wp-config.php"}, To: "/x.zip"}, "wp-config")
	// ".." is cleaned before anything else: the archive lands inside the root, never at /etc
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/../../etc/x.zip"}); err != nil || !h.has("mv -n -- "+zipTmp(t, h, "etc/x.zip")+" "+root+"/etc/x.zip") || h.has(" /etc/x.zip") {
		t.Fatalf("%v", err)
	}
	h.exists[root+"/var.zip"] = true
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/var.zip"}, "zaten var")
	h.du = "5000000000\ttotal"
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/buyuk.zip"}, "çok büyük")
	h.du = ""
	h.fsHost.bkHost.fakeHost.failOn = "zip -r"
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/hata.zip"}, "sıkıştırılamadı")
	if !h.has("rm -f -- " + zipTmp(t, h, "hata.zip")) {
		t.Fatal("yarım arşiv silinmeli")
	}
	h.fsHost.bkHost.fakeHost.failOn = ""
	delete(h.exists, "/usr/bin/zip")
	fileErr(t, l, sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/yok.zip"}, "zip kurulu değil")
}

func zinfo(files, size int, extra string) string {
	return "Archive:  x.zip\n" + extra + "-rw-a--     2.0 unx      100 tx      50 defN 20-Jan-01 10:00 a.txt\n" +
		strconv.Itoa(files) + " files, " + strconv.Itoa(size) + " bytes uncompressed, 50 bytes compressed:  50.0%\n"
}

func (f *fakeHost) hasStdin(s string) bool {
	for _, x := range f.stdins {
		if x == s {
			return true
		}
	}
	return false
}

func TestFilesUnzip(t *testing.T) {
	h := newFX()
	l := &Linux{H: h}
	h.kinds[root] = "directory"
	h.zipinfo, h.names = zinfo(2, 1000, ""), "a.txt\nsub/b.txt\n"
	res, err := l.Files("ornek.com", sites.FileOp{Op: "unzip", Path: "/paket.zip"})
	if err != nil || res.Count != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	// extracts beside the archive, never overwrites by default, repairs "everyone may write"
	if !h.has("unzip -q -n -d "+root+" "+root+"/paket.zip -x wp-config.php") && !h.has("unzip -q -n -d "+root+" "+root+"/paket.zip") {
		t.Fatalf("%v", h.cmds)
	}
	if !h.has("-perm -002 -exec chmod o-w {} +") {
		t.Fatalf("herkese-yazma düzeltmesi yok: %v", h.cmds)
	}
	h.kinds[root+"/hedef"] = "directory"
	h.exists[root+"/hedef"] = true
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "unzip", Path: "/paket.zip", To: "/hedef", Overwrite: true}); err != nil || !h.has("unzip -q -o -d "+root+"/hedef "+root+"/paket.zip") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	// wp-config.php in the archive never replaces the real one at the root
	h.names = "wp-config.php\nindex.php\n"
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "unzip", Path: "/paket.zip"}); err != nil || !h.has("-x wp-config.php") {
		t.Fatalf("%v %v", err, h.cmds)
	}
	// refusals
	h.names = "a.txt\n"
	h.zipinfo = zinfo(1, 10, "lrwxrwxrwx  2.0 unx        9 bx        9 stor 20-Jan-01 10:00 link\n")
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "sembolik bağlantı")
	h.zipinfo = zinfo(1, 10, "")
	for _, bad := range []string{"../x\n", "/etc/passwd\n", "a/../../x\n", "a\\..\\x\n"} {
		h.names = bad
		fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "geçersiz yol")
	}
	h.names = "a\n"
	h.zipinfo = zinfo(1, sites.MaxUnzipBytes+1, "")
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "çok büyük")
	h.zipinfo = zinfo(sites.MaxUnzipFiles+1, 10, "")
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "çok büyük")
	h.zipinfo = "not a zip"
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "okunamadı")
	h.zipinfo = zinfo(1, 10, "")
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.tar"}, ".zip")
	h.links[root+"/etc/x.zip"] = "/etc/x.zip" // a link to an archive outside the root
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/etc/x.zip"}, "dışına")
	h.kinds[root+"/klasor.zip"] = "directory"
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/klasor.zip"}, "dosya değil")
	h.links[root+"/out"] = "/etc"
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip", To: "/out"}, "")
	h.kinds[root+"/dosya"] = "regular file"
	h.exists[root+"/dosya"] = true
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip", To: "/dosya"}, "klasör olmalı")
	delete(h.exists, "/usr/bin/unzip")
	fileErr(t, l, sites.FileOp{Op: "unzip", Path: "/paket.zip"}, "unzip kurulu değil")
}

func TestFilesTrashRoundTrip(t *testing.T) {
	h := newFX()
	l := &Linux{H: h}
	h.kinds[root+"/klasor"] = "directory"
	res, err := l.Files("ornek.com", sites.FileOp{Op: "trash", Path: "/klasor"})
	if err != nil || !sites.ValidTrashID(res.Note) {
		t.Fatalf("%v %+v", err, res)
	}
	trash := "/srv/sites/ornek.com/.trash"
	dir := trash + "/" + res.Note
	if !h.has("install -d -m 0700 -- "+trash) || !h.has("mkdir -m 0700 -- "+dir) || !h.has("mv -n -- "+root+"/klasor "+dir+"/item") {
		t.Fatalf("%v", h.cmds)
	}
	if !h.hasStdin("d|/klasor\n") {
		t.Fatal(".meta içeriği yok")
	}
	// the trash sits next to public/, not inside it
	if strings.HasPrefix(trash, root) {
		t.Fatal("çöp kutusu web kökünün içinde")
	}
	fileErr(t, l, sites.FileOp{Op: "trash", Path: "/"}, "kendisi")
	fileErr(t, l, sites.FileOp{Op: "trash", Path: "/wp-config.php"}, "wp-config")
	fileErr(t, l, sites.FileOp{Op: "trash", Path: "/a\nb"}, "satır sonu")
	h.trashN = sites.MaxTrashEntries
	fileErr(t, l, sites.FileOp{Op: "trash", Path: "/x"}, "dolu")
	h.trashN = 0

	// list
	h.exists[trash] = true
	h.metas = trash + "/1700000100-aaaaaaaa/.meta:d|/eski klasör\n" + trash + "/1700000200-bbbbbbbb/.meta:f|/wp-content/a.txt\n" + trash + "/xx/.meta:f|/zararli\n" + trash + "/1700000300-cccccccc/.meta:f|relative\n"
	h.sizes = "4\t" + trash + "/1700000100-aaaaaaaa\n8\t" + trash + "/1700000200-bbbbbbbb\n12\t" + trash + "\n"
	lr, err := l.Files("ornek.com", sites.FileOp{Op: "trash_list"})
	if err != nil || len(lr.Trash) != 2 {
		t.Fatalf("%v %+v", err, lr.Trash)
	}
	if lr.Trash[0].ID != "1700000200-bbbbbbbb" || lr.Trash[0].Size != 8192 || lr.Trash[1].Path != "/eski klasör" || lr.Trash[1].Type != "dir" || lr.Trash[0].At != 1700000200 {
		t.Fatalf("%+v", lr.Trash)
	}
	if !h.has("-mtime +30 -exec rm -rf -- {} +") {
		t.Fatal("süresi dolanlar silinmeli")
	}

	// restore: original place, other place, taken place, bad id, escape attempt
	id := "1700000200-bbbbbbbb"
	h.catMeta[trash+"/"+id+"/.meta"] = "f|/wp-content/a.txt\n"
	if r, err := l.Files("ornek.com", sites.FileOp{Op: "trash_restore", ID: id}); err != nil || r.Note != "/wp-content/a.txt" || !h.has("mv -n -- "+trash+"/"+id+"/item "+root+"/wp-content/a.txt") || !h.has("rm -rf -- "+trash+"/"+id) {
		t.Fatalf("%v %+v %v", err, r, h.cmds)
	}
	if r, err := l.Files("ornek.com", sites.FileOp{Op: "trash_restore", ID: id, To: "/baska/ad.txt"}); err != nil || r.Note != "/baska/ad.txt" {
		t.Fatalf("%v %+v", err, r)
	}
	h.exists[root+"/wp-content/a.txt"] = true
	fileErr(t, l, sites.FileOp{Op: "trash_restore", ID: id}, "zaten var")
	for _, bad := range []string{"", "../x", "1-2", "1700000200-BBBBBBBB", id + "/../.."} {
		fileErr(t, l, sites.FileOp{Op: "trash_restore", ID: bad}, "kimliği")
		fileErr(t, l, sites.FileOp{Op: "trash_purge", ID: bad}, "kimliği")
	}
	fileErr(t, l, sites.FileOp{Op: "trash_restore", ID: "1700000999-dddddddd"}, "böyle bir öğe yok")
	h.catMeta[trash+"/"+id+"/.meta"] = "f|/../../etc/cron.d/x\n"
	delete(h.exists, root+"/wp-content/a.txt")
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "trash_restore", ID: id}); err != nil && h.has("/etc/cron.d") {
		t.Fatal("bozuk kayıt kök dışına yazdı")
	}
	if h.has("mv -n -- " + trash + "/" + id + "/item /etc") {
		t.Fatal("kök dışına taşındı")
	}

	// purge / empty are permanent and only touch the trash
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "trash_purge", ID: id}); err != nil || !h.has("rm -rf -- "+trash+"/"+id) {
		t.Fatal(err)
	}
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "trash_empty"}); err != nil || !h.has("find "+trash+" -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +") {
		t.Fatal(err)
	}
}

func TestFilesAppUsesCurrentRelease(t *testing.T) {
	h := newFX()
	h.fsHost.bkHost.wp, h.fsHost.bkHost.app = false, true
	l := &Linux{H: h}
	cur := "/srv/sites/ornek.com/current"
	h.find = "d\t4096\t1.0\t755\tpublic\x00f\t10\t1.0\t644\tpackage.json\x00"
	res, err := l.Files("ornek.com", sites.FileOp{Op: "list", Path: "/"})
	if err != nil || len(res.Entries) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if !h.has("realpath -e -- "+cur) || h.has("realpath -e -- /srv/sites/ornek.com/public") {
		t.Fatalf("uygulama için kök current olmalı: %v", h.cmds)
	}
	// nothing can leave the release: the panel-managed .env is one level up
	for _, p := range []string{"/../.env", "../../.env"} {
		_, _ = l.Files("ornek.com", sites.FileOp{Op: "read", Path: p})
	}
	if h.has("/srv/sites/ornek.com/.env") {
		t.Fatalf(".env ye ulaşıldı: %v", h.cmds)
	}
	h.links[cur+"/env-link"] = "/srv/sites/ornek.com/.env"
	fileErr(t, l, sites.FileOp{Op: "read", Path: "/env-link"}, "dışına")
	// the trash of an app also lives outside the release
	if _, err := l.Files("ornek.com", sites.FileOp{Op: "trash", Path: "/package.json"}); err != nil || !h.has("install -d -m 0700 -- /srv/sites/ornek.com/.trash") {
		t.Fatalf("%v", err)
	}
	// no release yet
	h.missing[cur] = true
	fileErr(t, l, sites.FileOp{Op: "list", Path: "/"}, "yayınlanmış")
}

// zipTmp: ajanın en son `dest` için seçtiği geçici arşiv yolu (ad rastgele: dest.<hex>.bektos-new).
func zipTmp(t *testing.T, h *fxHost, rel string) string {
	t.Helper()
	pre, suf := root+"/"+rel+".", ".bektos-new"
	found := ""
	for _, c := range h.cmds {
		for _, f := range strings.Fields(c) {
			if strings.HasPrefix(f, pre) && strings.HasSuffix(f, suf) && len(f) == len(pre)+8+len(suf) {
				found = f
			}
		}
	}
	if found == "" {
		t.Fatalf("%s için geçici arşiv bulunamadı: %v", rel, h.cmds)
	}
	return found
}

// DOSY-SAG-5: geçici arşiv adı sabitti; artakalan yarım arşive Info-ZIP girdi ekler ve karışık içerik
// teslim edilirdi. Artık her işlem kendi rastgele adını kullanır, eski artık hiç dokunulmaz.
func TestFilesZipTmpNameUnique(t *testing.T) {
	h := newFX()
	l := &Linux{H: h}
	h.du = "100\t" + root + "/a\n100\ttotal"
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		to := "/x" + strconv.Itoa(i) + ".zip"
		if _, err := l.Files("ornek.com", sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: to}); err != nil {
			t.Fatal(err)
		}
		seen[zipTmp(t, h, "x"+strconv.Itoa(i)+".zip")] = true
	}
	// aynı hedef iki kez: farklı geçici yollar
	var tmps []string
	for i := 0; i < 2; i++ {
		delete(h.exists, root+"/ayni.zip")
		if _, err := l.Files("ornek.com", sites.FileOp{Op: "zip", Paths: []string{"/a"}, To: "/ayni.zip"}); err != nil {
			t.Fatal(err)
		}
		tmps = append(tmps, zipTmp(t, h, "ayni.zip"))
	}
	if tmps[0] == tmps[1] {
		t.Fatalf("aynı geçici ad yeniden kullanıldı: %s", tmps[0])
	}
	if strings.HasSuffix(tmps[0], "/ayni.zip.bektos-new") {
		t.Fatal("sabit ad kullanılmamalı")
	}
}

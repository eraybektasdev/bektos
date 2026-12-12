package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// sxHost is a small stateful machine for the SFTP account operations: files, directories, mounts, users.
type sxHost struct {
	cmds      []string
	stdins    []string
	files     map[string]string
	modes     map[string]os.FileMode
	dirs      map[string]bool
	mounts    map[string]bool
	users     map[string]bool
	du        map[string]string
	links     map[string]string
	noSSH     bool
	noInclude bool
	sshdFails bool
	failOn    string
	suggest   string
}

func newSX() *sxHost {
	return &sxHost{files: map[string]string{}, modes: map[string]os.FileMode{}, mounts: map[string]bool{}, users: map[string]bool{}, du: map[string]string{}, links: map[string]string{},
		dirs: map[string]bool{"/srv/sites/ornek.com": true, "/srv/sites/ornek.com/public": true, "/srv/sites/ornek.com/public/uploads": true, "/srv/sites/ornek.com/releases": true}}
}

func (h *sxHost) has(sub string) bool { return h.idx(sub) >= 0 }
func (h *sxHost) idx(sub string) int {
	for i, c := range h.cmds {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func (h *sxHost) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	h.cmds = append(h.cmds, c)
	h.stdins = append(h.stdins, stdin)
	if h.failOn != "" && strings.Contains(c, h.failOn) {
		return "", errString("boom")
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	switch name {
	case "test":
		switch args[0] {
		case "-x":
			if h.noSSH && last == "/usr/sbin/sshd" {
				return "", errNo
			}
			return "", nil
		case "-d":
			if h.dirs[last] {
				return "", nil
			}
			return "", errNo
		default:
			if _, ok := h.files[last]; ok {
				return "", nil
			}
			return "", errNo
		}
	case "cat":
		if last == "/etc/ssh/sshd_config" {
			if h.noInclude {
				return "Port 22\n", nil
			}
			return "Include /etc/ssh/sshd_config.d/*.conf\nPort 22\n", nil
		}
		if v, ok := h.files[last]; ok {
			return v, nil
		}
		return "", errNo
	case "ls":
		var out []string
		pre := last + "/"
		for p := range h.files {
			if strings.HasPrefix(p, pre) && !strings.Contains(strings.TrimPrefix(p, pre), "/") {
				out = append(out, strings.TrimPrefix(p, pre))
			}
		}
		return strings.Join(out, "\n"), nil
	case "id":
		return "1001", nil
	case "readlink":
		if t, ok := h.links[last]; ok {
			return t, nil
		}
		if !h.dirs[last] {
			return "", errNo
		}
		return last, nil
	case "du":
		if v, ok := h.du[last]; ok {
			return v + "\t" + last, nil
		}
		return "10\t" + last, nil
	case "findmnt":
		var out []string
		for m := range h.mounts {
			out = append(out, m)
		}
		return strings.Join(out, "\n"), nil
	case "sshd":
		if args[0] == "-t" && h.sshdFails {
			return "", errString("bad config")
		}
		if args[0] == "-T" {
			return "port 22\n", nil
		}
	case "useradd":
		h.users[last] = true
	case "userdel":
		delete(h.users, last)
	case "install":
		if args[0] == "-d" {
			h.dirs[last] = true
		}
	case "rmdir":
		delete(h.dirs, last)
	case "find":
		return h.suggest, nil
	case "mountpoint":
		if h.mounts[last] {
			return "", nil
		}
		return "", errNo
	case "systemctl":
		if len(args) >= 3 && args[0] == "is-active" {
			for p, v := range h.files {
				if strings.HasSuffix(p, "/"+last) {
					for _, ln := range strings.Split(v, "\n") {
						if w, ok := strings.CutPrefix(ln, "Where="); ok && !h.mounts[w] {
							return "", errNo
						}
					}
				}
			}
		}
		if len(args) >= 3 && args[0] == "enable" {
			// the unit's Where= becomes a mount
			for p, v := range h.files {
				if strings.HasSuffix(p, "/"+last) {
					for _, ln := range strings.Split(v, "\n") {
						if w, ok := strings.CutPrefix(ln, "Where="); ok {
							h.mounts[w] = true
						}
					}
				}
			}
		}
		if len(args) >= 3 && args[0] == "disable" {
			for p, v := range h.files {
				if strings.HasSuffix(p, "/"+last) {
					for _, ln := range strings.Split(v, "\n") {
						if w, ok := strings.CutPrefix(ln, "Where="); ok {
							delete(h.mounts, w)
						}
					}
				}
			}
		}
	}
	return "", nil
}

func (h *sxHost) WriteFile(p string, d []byte, m os.FileMode) error {
	h.files[p] = string(d)
	h.modes[p] = m
	return nil
}
func (h *sxHost) Remove(p string) error { delete(h.files, p); return nil }

func sxLinux() (*Linux, *sxHost) {
	h := newSX()
	return &Linux{H: h}, h
}

func sxCall(t *testing.T, l *Linux, op sites.ExtOp) (sites.SFTPAccountsResult, error) {
	t.Helper()
	op.Domain = "ornek.com"
	r, err := l.Ext(op)
	var res sites.SFTPAccountsResult
	if err == nil {
		if e := json.Unmarshal(r.Data, &res); e != nil {
			t.Fatal(e)
		}
	}
	return res, err
}

func sxAdd(name, dir string, extra map[string]string, num map[string]int) sites.ExtOp {
	s := map[string]string{"name": name, "dir": dir}
	for k, v := range extra {
		s[k] = v
	}
	return sites.ExtOp{Op: "sftpx.add", Str: s, Num: num}
}

func TestSystemdEscapePath(t *testing.T) {
	for in, want := range map[string]string{
		"/var/lib/bektosjail/wabc_deploy/files": "var-lib-bektosjail-wabc_deploy-files",
		"/srv/a-b/c":                            `srv-a\x2db-c`,
		"/":                                     "-",
		"/.hidden/x":                            `\x2ehidden-x`,
	} {
		if got := systemdEscapePath(in); got != want {
			t.Errorf("%q: %q, beklenen %q", in, got, want)
		}
	}
}

func TestSFTPXAddPassword(t *testing.T) {
	l, h := sxLinux()
	id := ident("ornek.com")
	login := id + "_deploy"
	res, err := sxCall(t, l, sxAdd("deploy", "public", nil, map[string]int{"quota_mb": 500}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Password) != 20 || res.Account == nil || res.Account.User != login || !res.Account.HasPassword || res.Account.HasKey || res.Account.QuotaMB != 500 || res.Account.Dir != "public" {
		t.Fatalf("%+v", res)
	}
	if !h.has("useradd -o -u 1001 -g 1001 -M -d /files -s /usr/sbin/nologin -c bektOS SFTP ornek.com " + login) {
		t.Fatalf("%v", h.cmds)
	}
	// the password goes through stdin only
	if strings.Contains(strings.Join(h.cmds, "\n"), res.Password) {
		t.Fatal("parola komut satırında")
	}
	found := false
	for _, s := range h.stdins {
		if s == login+":"+res.Password+"\n" {
			found = true
		}
	}
	if !found {
		t.Fatal("chpasswd stdin yok")
	}
	// jail: root-owned, the only content is the mount point; the unit mounts the site folder there
	jail := "/var/lib/bektosjail/" + login
	if !h.has("install -d -m 0755 -o root -g root "+jail) || !h.has("install -d -m 0755 -o root -g root "+jail+"/files") {
		t.Fatalf("%v", h.cmds)
	}
	unit := "var-lib-bektosjail-" + login + "-files.mount"
	u := h.files["/etc/systemd/system/"+unit]
	for _, w := range []string{"What=/srv/sites/ornek.com/public\n", "Where=" + jail + "/files\n", "Options=bind\n", "WantedBy=multi-user.target"} {
		if !strings.Contains(u, w) {
			t.Fatalf("birim: %q yok\n%s", w, u)
		}
	}
	if !h.has("systemctl enable --now "+unit) || !h.mounts[jail+"/files"] {
		t.Fatalf("%v", h.cmds)
	}
	conf := h.files[sftpxConf]
	for _, w := range []string{"Match User " + login, "ChrootDirectory " + jail, "ForceCommand internal-sftp -d /files -P " + sftpNoLinks + "\n", "PasswordAuthentication yes", "PermitTTY no", "AllowTcpForwarding no", "AuthorizedKeysFile /etc/ssh/bektos-keys/%u"} {
		if !strings.Contains(conf, w) {
			t.Fatalf("%q yok:\n%s", w, conf)
		}
	}
	if strings.Contains(conf, "-R") {
		t.Fatal("yazılabilir hesap -R almamalı")
	}
	if h.modes[sftpxState+"/ornek.com.json"] != 0o600 {
		t.Fatal("durum dosyası root'a özel olmalı")
	}
	// sshd was validated before the reload
	if h.idx("sshd -t") < 0 || h.idx("systemctl reload ssh") < h.idx("sshd -t") {
		t.Fatalf("%v", h.cmds)
	}
	// list: no secrets, quota usage measured
	h.du["/srv/sites/ornek.com/public"] = "2048"
	lr, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.list"})
	if err != nil || len(lr.Accounts) != 1 || lr.Password != "" || lr.Accounts[0].UsedKB != 2048 || !lr.Accounts[0].Mounted || !lr.SSHInstalled {
		t.Fatalf("%v %+v", err, lr)
	}
}

func TestSFTPXAddKeyOnlyReadOnly(t *testing.T) {
	l, h := sxLinux()
	login := ident("ornek.com") + "_cdn"
	res, err := sxCall(t, l, sxAdd("cdn", "public/uploads", map[string]string{"auth": "key", "key": goodKey}, map[string]int{"read_only": 1}))
	if err != nil || res.Password != "" || res.Account.HasPassword || !res.Account.HasKey || !res.Account.ReadOnly {
		t.Fatalf("%v %+v", err, res)
	}
	for _, s := range h.stdins {
		if strings.Contains(s, ":") && strings.HasPrefix(s, login) {
			t.Fatal("anahtar-only hesapta parola ayarlanmamalı")
		}
	}
	conf := h.files[sftpxConf]
	if !strings.Contains(conf, "ForceCommand internal-sftp -d /files -R") || !strings.Contains(conf, "PasswordAuthentication no") {
		t.Fatalf("%s", conf)
	}
	if h.files[sftpKeysDir+"/"+login] != goodKey+"\n" || h.modes[sftpKeysDir+"/"+login] != 0o644 {
		t.Fatal("anahtar dosyası")
	}
	// key-only: the key cannot be removed (it would leave no way in)
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.keyclear", Str: map[string]string{"name": "cdn"}}); err == nil {
		t.Fatal("tek giriş yöntemi silinebildi")
	}
	// give it a password, then the key may go
	if r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.password", Str: map[string]string{"name": "cdn"}}); err != nil || len(r.Password) != 20 || !strings.Contains(h.files[sftpxConf], "PasswordAuthentication yes") {
		t.Fatalf("%v %+v", err, r)
	}
	if r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.keyclear", Str: map[string]string{"name": "cdn"}}); err != nil || r.Account.HasKey {
		t.Fatalf("%v", err)
	}
	if _, ok := h.files[sftpKeysDir+"/"+login]; ok {
		t.Fatal("anahtar dosyası silinmeli")
	}
	if !h.has("pkill -f ^sshd: " + login + "[ @]") {
		t.Fatal("açık oturumlar kapatılmalı")
	}
}

func TestSFTPXValidation(t *testing.T) {
	l, h := sxLinux()
	bad := func(op sites.ExtOp, want string) {
		t.Helper()
		if _, err := sxCall(t, l, op); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: beklenen %q, gelen %v", op.Str, want, err)
		}
	}
	for _, n := range []string{"", "a", "Deploy", "1abc", "dep-loy", "dep_loy", "uzunuzunuzunuzun", "x y", "../x", ""} {
		bad(sxAdd(n, "public", nil, nil), "hesap adı")
	}
	for _, d := range []string{"", "/public", "../etc", "public/../../etc", "public/", ".env", "public/.git", "a//b", "a b", "public\n", "~", "a\\b", "public/./x"} {
		bad(sxAdd("deploy", d, nil, nil), "klasör")
	}
	bad(sxAdd("deploy", "public", nil, map[string]int{"quota_mb": -1}), "kota")
	bad(sxAdd("deploy", "public", nil, map[string]int{"quota_mb": sites.MaxSFTPQuotaMB + 1}), "kota")
	bad(sxAdd("deploy", "public", map[string]string{"auth": "magic"}, nil), "giriş yöntemi")
	bad(sxAdd("deploy", "public", map[string]string{"auth": "key"}, nil), "anahtar")
	bad(sxAdd("deploy", "public", map[string]string{"auth": "both", "key": `command="rm -rf /" ` + goodKey}, nil), "anahtar")
	bad(sxAdd("deploy", "yok", nil, nil), "bulunamadı")
	h.links["/srv/sites/ornek.com/public/link"] = "/etc" // a symlink: resolves elsewhere
	bad(sxAdd("deploy", "public/link", nil, nil), "sembolik")
	if h.has("useradd") {
		t.Fatal("geçersiz istek sistemde değişiklik yapmamalı")
	}
}

func TestSFTPXRefusals(t *testing.T) {
	l, h := sxLinux()
	h.noSSH = true
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err == nil || !strings.Contains(err.Error(), "openssh") {
		t.Fatalf("%v", err)
	}
	h.noSSH, h.noInclude = false, true
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err == nil || !strings.Contains(err.Error(), "sshd_config.d") {
		t.Fatalf("%v", err)
	}
	h.noInclude = false
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := sxCall(t, l, sxAdd("deploy", "public/uploads", nil, nil)); err == nil || !strings.Contains(err.Error(), "zaten var") {
		t.Fatalf("%v", err)
	}
	// the cap
	for i := 0; i < sites.MaxSFTPAccounts-1; i++ {
		if _, err := sxCall(t, l, sxAdd("acct"+string(rune('a'+i)), "public", nil, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sxCall(t, l, sxAdd("fazla", "public", nil, nil)); err == nil || !strings.Contains(err.Error(), "en fazla") {
		t.Fatalf("%v", err)
	}
	// suspended site: nothing that opens access
	h.files["/var/lib/bektos/suspended/ornek.com.json"] = `{"at":"2026-01-01T00:00:00Z","kind":"wordpress"}`
	if _, err := sxCall(t, l, sxAdd("yeni", "public", nil, nil)); err == nil || !strings.Contains(err.Error(), "askıya") {
		t.Fatalf("%v", err)
	}
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.password", Str: map[string]string{"name": "deploy"}}); err == nil {
		t.Fatal("askıdaki sitede parola yenilenemez")
	}
	// ...but reading and deleting stay possible
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.list"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.delete", Str: map[string]string{"name": "deploy"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.list", Domain: "../x"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.password", Str: map[string]string{"name": "olmayan"}}); err == nil {
		t.Fatal("olmayan hesap")
	}
}

func TestSFTPXRollbackOnSshdFailure(t *testing.T) {
	l, h := sxLinux()
	h.sshdFails = true
	login := ident("ornek.com") + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", map[string]string{"auth": "both", "key": goodKey}, nil)); err == nil || !strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("%v", err)
	}
	if h.users[login] {
		t.Fatal("kullanıcı geri alınmalı")
	}
	if _, ok := h.files[sftpxConf]; ok {
		t.Fatal("sshd ayarı geri alınmalı")
	}
	if _, ok := h.files[sftpxState+"/ornek.com.json"]; ok {
		t.Fatal("durum kaydı kalmamalı")
	}
	if _, ok := h.files[sftpKeysDir+"/"+login]; ok {
		t.Fatal("anahtar kalmamalı")
	}
	if len(h.mounts) != 0 || h.files["/etc/systemd/system/var-lib-bektosjail-"+login+"-files.mount"] != "" {
		t.Fatal("bağlama geri alınmalı")
	}
	if h.has("rm -rf") {
		t.Fatal("hiçbir yerde rm -rf kullanılmamalı")
	}
	// a failing mount is a failure too
	h.sshdFails, h.failOn = false, "systemctl enable --now"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err == nil || h.users[login] {
		t.Fatalf("%v", err)
	}
}

func TestSFTPXUpdate(t *testing.T) {
	l, h := sxLinux()
	login := ident("ornek.com") + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	unit := "var-lib-bektosjail-" + login + "-files.mount"
	// read-only and quota only: no remount
	n := len(h.cmds)
	if r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": "deploy"}, Num: map[string]int{"read_only": 1, "quota_mb": 100}}); err != nil || !r.Account.ReadOnly || r.Account.QuotaMB != 100 {
		t.Fatalf("%v %+v", err, r)
	}
	if !strings.Contains(h.files[sftpxConf], "internal-sftp -d /files -R") {
		t.Fatal("-R yok")
	}
	for _, c := range h.cmds[n:] {
		if strings.Contains(c, "systemctl restart") {
			t.Fatal("klasör değişmedi, yeniden bağlanmamalı")
		}
	}
	// the folder changes: the unit is rewritten and the mount restarted; sessions are ended
	if r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": "deploy", "dir": "public/uploads"}}); err != nil || r.Account.Dir != "public/uploads" {
		t.Fatalf("%v %+v", err, r)
	}
	if !strings.Contains(h.files["/etc/systemd/system/"+unit], "What=/srv/sites/ornek.com/public/uploads\n") || !h.has("systemctl restart "+unit) {
		t.Fatalf("%v", h.cmds)
	}
	// bad input changes nothing
	for _, op := range []sites.ExtOp{
		{Op: "sftpx.update", Str: map[string]string{"name": "deploy", "dir": "../etc"}},
		{Op: "sftpx.update", Str: map[string]string{"name": "deploy", "dir": "yok"}},
		{Op: "sftpx.update", Str: map[string]string{"name": "deploy"}, Num: map[string]int{"quota_mb": -5}},
	} {
		if _, err := sxCall(t, l, op); err == nil {
			t.Errorf("kabul edildi: %+v", op)
		}
	}
	if st := h.files[sftpxState+"/ornek.com.json"]; !strings.Contains(st, `"dir":"public/uploads"`) || !strings.Contains(st, `"quota_mb":100`) {
		t.Fatalf("%s", st)
	}
	// a failing restart keeps the old folder
	h.failOn = "systemctl restart"
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": "deploy", "dir": "public"}}); err == nil {
		t.Fatal("yeniden bağlama hatası bildirilmeli")
	}
	if !strings.Contains(h.files["/etc/systemd/system/"+unit], "What=/srv/sites/ornek.com/public/uploads\n") {
		t.Fatal("eski klasör geri yazılmalı")
	}
}

func TestSFTPXDelete(t *testing.T) {
	l, h := sxLinux()
	login := ident("ornek.com") + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", map[string]string{"auth": "both", "key": goodKey}, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := sxCall(t, l, sxAdd("other", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	h.cmds = nil
	r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.delete", Str: map[string]string{"name": "deploy"}})
	if err != nil || len(r.Accounts) != 1 || r.Accounts[0].Name != "other" {
		t.Fatalf("%v %+v", err, r)
	}
	// order: the sshd block goes first, then sessions end, the mount is released, the jail is emptied with rmdir, the login last
	exact := func(c string) int {
		for i, x := range h.cmds {
			if x == c {
				return i
			}
		}
		return -1
	}
	reload, kill, disable, rmFiles, rmJail, userdel := h.idx("systemctl reload ssh"), h.idx("pkill"), h.idx("systemctl disable --now"), exact("rmdir /var/lib/bektosjail/"+login+"/files"), exact("rmdir /var/lib/bektosjail/"+login), h.idx("userdel -f "+login)
	if !(reload >= 0 && reload < kill && kill < disable && disable < rmFiles && rmFiles < rmJail && rmJail < userdel) {
		t.Fatalf("sıra yanlış %d %d %d %d %d %d: %v", reload, kill, disable, rmFiles, rmJail, userdel, h.cmds)
	}
	if h.has("rm -rf") || h.has("rm -r") {
		t.Fatal("jail içeriği silinmemeli: yalnız rmdir")
	}
	if strings.Contains(h.files[sftpxConf], login) || h.users[login] || len(h.mounts) != 1 {
		t.Fatal("hesap tamamen kalkmalı")
	}
	if _, ok := h.files[sftpKeysDir+"/"+login]; ok {
		t.Fatal("anahtar silinmeli")
	}
	// the last account: drop-in and state file disappear
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.delete", Str: map[string]string{"name": "other"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.files[sftpxConf]; ok {
		t.Fatal("boş drop-in kalmamalı")
	}
	if _, ok := h.files[sftpxState+"/ornek.com.json"]; ok {
		t.Fatal("boş durum dosyası kalmamalı")
	}
}

func TestSFTPXSweepQuota(t *testing.T) {
	l, h := sxLinux()
	login := ident("ornek.com") + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, map[string]int{"quota_mb": 100})); err != nil {
		t.Fatal(err)
	}
	if _, err := sxCall(t, l, sxAdd("free", "public/uploads", nil, nil)); err != nil { // no quota: never measured
		t.Fatal(err)
	}
	sweep := func() []sites.SFTPQuotaEvent {
		r, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"})
		if err != nil {
			t.Fatal(err)
		}
		var ev []sites.SFTPQuotaEvent
		_ = json.Unmarshal(r.Data, &ev)
		return ev
	}
	h.du["/srv/sites/ornek.com/public"] = "50000"
	if ev := sweep(); len(ev) != 0 {
		t.Fatalf("%+v", ev)
	}
	h.du["/srv/sites/ornek.com/public"] = "102400" // exactly the quota counts as full
	ev := sweep()
	if len(ev) != 1 || !ev[0].Over || ev[0].Domain != "ornek.com" || ev[0].Name != "deploy" || ev[0].UsedMB != 100 {
		t.Fatalf("%+v", ev)
	}
	conf := h.files[sftpxConf]
	if !strings.Contains(conf, "internal-sftp -d /files -P "+sftpxOverDeny) {
		t.Fatalf("%s", conf)
	}
	if strings.Contains(sftpxOverDeny, "remove") || strings.Contains(sftpxOverDeny, "rmdir") {
		t.Fatal("silme engellenmemeli: yer açılabilmeli")
	}
	// the account without a quota is only denied links (as every account), not writes
	if strings.Count(conf, "-P "+sftpxOverDeny) != 1 || !strings.Contains(conf, "internal-sftp -d /files -P "+sftpNoLinks+"\n") {
		t.Fatal("kotasız hesap kısıtlanmamalı")
	}
	if !h.has("pkill -f ^sshd: " + login + "[ @]") {
		t.Fatal("açık oturumlar kapatılmalı")
	}
	if ev := sweep(); len(ev) != 0 { // no repeated event while it stays full
		t.Fatalf("%+v", ev)
	}
	h.du["/srv/sites/ornek.com/public"] = "1024"
	if ev := sweep(); len(ev) != 1 || ev[0].Over {
		t.Fatalf("%+v", ev)
	}
	if strings.Contains(h.files[sftpxConf], "-P "+sftpxOverDeny) {
		t.Fatal("kısıt kalkmalı")
	}
	// the quota is raised/removed while over: the account is released at once
	h.du["/srv/sites/ornek.com/public"] = "999999"
	sweep()
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": "deploy"}, Num: map[string]int{"quota_mb": 0}}); err != nil || strings.Contains(h.files[sftpxConf], "-P "+sftpxOverDeny) {
		t.Fatalf("%v", err)
	}
}

func TestSFTPXSuggestDirs(t *testing.T) {
	l, h := sxLinux()
	h.suggest = "public\npublic/wp-content\n.trash\n../etc\nreleases\n\n"
	r, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.list"})
	if err != nil || strings.Join(r.Dirs, ",") != "public,public/wp-content,releases" {
		t.Fatalf("%v %v", err, r.Dirs)
	}
}

func TestDeprovisionPurgesSFTPAccounts(t *testing.T) {
	l, h := sxLinux()
	id := ident("ornek.com")
	login := id + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	// the main login of the site is enabled too
	h.files[sftpState+"/ornek.com"] = id + "\n"
	h.files[sftpKeysDir+"/"+id] = goodKey
	h.cmds = nil
	if err := l.Deprovision("ornek.com"); err != nil {
		t.Fatal(err)
	}
	accUser, siteUser := h.idx("userdel -f "+login), h.idx("userdel --remove "+id)
	if accUser < 0 || siteUser < 0 || accUser > siteUser {
		t.Fatalf("hesap kullanıcısı site kullanıcısından önce silinmeli: %d %d", accUser, siteUser)
	}
	if _, ok := h.files[sftpxState+"/ornek.com.json"]; ok {
		t.Fatal("durum dosyası silinmeli")
	}
	if _, ok := h.files[sftpxConf]; ok {
		t.Fatal("sshd ayarı silinmeli")
	}
	if _, ok := h.files[sftpState+"/ornek.com"]; ok {
		t.Fatal("ana SFTP işareti silinmeli")
	}
	if _, ok := h.files[sftpKeysDir+"/"+id]; ok {
		t.Fatal("ana SFTP anahtarı silinmeli")
	}
	if h.has("rm -rf -- /var/lib/bektosjail") {
		t.Fatal("jail rm -rf ile silinmemeli (bağlı site klasörüne dokunabilir)")
	}
}

// userdelBusyHost: userdel refuses ("currently used by process") the first n times, like it does while the site's
// processes are still shutting down.
type userdelBusyHost struct {
	*sxHost
	busy int
}

func (h *userdelBusyHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "userdel" && h.busy > 0 {
		h.busy--
		h.cmds = append(h.cmds, name+" "+strings.Join(args, " "))
		return "", errString("userdel: exit status 8: userdel: user x is currently used by process 123")
	}
	return h.sxHost.Run(ctx, stdin, name, args...)
}

func TestUserdelRetriesWhileProcessesLinger(t *testing.T) {
	base := newSX()
	h := &userdelBusyHost{sxHost: base, busy: 2}
	l := &Linux{H: h}
	if _, err := l.userdel(context.Background(), "wabc"); err != nil {
		t.Fatalf("üçüncü denemede başarmalıydı: %v", err)
	}
	if n := strings.Count(strings.Join(base.cmds, "\n"), "userdel --remove wabc"); n != 3 {
		t.Errorf("userdel denemesi = %d, 3 bekleniyordu", n)
	}
	if !base.has("pkill -KILL -u wabc") || !base.has("sleep 1") {
		t.Errorf("SIGKILL ve bekleme eksik: %v", base.cmds)
	}
	h.busy = 99
	if _, err := l.userdel(context.Background(), "wabc"); err == nil {
		t.Error("hep meşgulse hata dönmeliydi")
	}
	h2 := &userdelBusyHost{sxHost: newSX()}
	h2.sxHost.failOn = "userdel"
	n0 := len(h2.cmds)
	_, _ = (&Linux{H: h2}).userdel(context.Background(), "wabc")
	if got := len(h2.sxHost.cmds) - n0; got != 1 {
		t.Errorf("başka hatalarda yeniden denenmemeli, komut sayısı = %d", got)
	}
}

// duLockHost records whether the agent lock was free whenever `du` ran, and how often it ran.
type duLockHost struct {
	*sxHost
	l      *Linux
	duRuns int
	heldDu int
}

func (d *duLockHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "du" {
		d.duRuns++
		if d.l.mu.TryLock() {
			d.l.mu.Unlock()
		} else {
			d.heldDu++
		}
	}
	return d.sxHost.Run(ctx, stdin, name, args...)
}

// `du` on a huge site takes minutes: it must run outside the agent-wide lock (list/add answer and the sweep), and
// accounts that share a folder are measured once.
func TestSFTPXMeasuresUsageOutsideLock(t *testing.T) {
	l, h := sxLinux()
	d := &duLockHost{sxHost: h, l: l}
	l.H = d
	if _, err := sxCall(t, l, sxAdd("aa", "public", nil, map[string]int{"quota_mb": 100})); err != nil {
		t.Fatal(err)
	}
	if _, err := sxCall(t, l, sxAdd("bb", "public", nil, map[string]int{"quota_mb": 200})); err != nil {
		t.Fatal(err)
	}
	d.duRuns, d.heldDu = 0, 0
	res, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.list"})
	if err != nil {
		t.Fatal(err)
	}
	if d.duRuns != 1 {
		t.Fatalf("aynı klasör bir kez ölçülmeli, du %d kez çalıştı", d.duRuns)
	}
	if len(res.Accounts) != 2 || res.Accounts[0].UsedKB < 0 || res.Accounts[1].UsedKB != res.Accounts[0].UsedKB {
		t.Fatalf("kullanım iki hesapta da görünmeli: %+v", res.Accounts)
	}
	d.duRuns = 0
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
		t.Fatal(err)
	}
	if d.duRuns == 0 {
		t.Fatal("tarama du çalıştırmadı")
	}
	if d.heldDu != 0 {
		t.Fatalf("du %d kez genel ajan kilidi tutulurken çalıştı", d.heldDu)
	}
}

// DOSY-SAG-2: sshd'ye uygulanamayan kota durumu diske kaydedilmiş kalıyor ve sonraki taramada
// "kayıtlı == hesaplanan" olduğu için hiç düzeltilmiyordu (hesap kota aşımına rağmen yazmaya devam eder).
func TestSFTPXSweepRevertsStateWhenApplyFails(t *testing.T) {
	l, h := sxLinux()
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, map[string]int{"quota_mb": 100})); err != nil {
		t.Fatal(err)
	}
	h.du["/srv/sites/ornek.com/public"] = "102400"
	h.sshdFails = true
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err == nil {
		t.Fatal("sshd hatası bildirilmeli")
	}
	if st := h.files[sftpxState+"/ornek.com.json"]; strings.Contains(st, `"over_quota":true`) {
		t.Fatalf("uygulanamayan durum kaydedilmiş kaldı: %s", st)
	}
	// sshd düzelince bir sonraki tarama aşımı yakalar ve uygular
	h.sshdFails = false
	r, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"})
	if err != nil {
		t.Fatal(err)
	}
	var ev []sites.SFTPQuotaEvent
	_ = json.Unmarshal(r.Data, &ev)
	if len(ev) != 1 || !ev[0].Over {
		t.Fatalf("olay kayboldu: %+v", ev)
	}
	if !strings.Contains(h.files[sftpxConf], "-P "+sftpxOverDeny) {
		t.Fatalf("kısıt uygulanmadı: %s", h.files[sftpxConf])
	}
}

// DOSY-SAG-4: klasör değişiminde bağlama yeniden kurulduktan sonra commit (sshd) başarısız olursa
// bağlama birimi yeni klasörde kalıyor, panel eski klasörü gösteriyordu.
func TestSFTPXUpdateRestoresMountWhenCommitFails(t *testing.T) {
	l, h := sxLinux()
	login := ident("ornek.com") + "_deploy"
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	unit := "var-lib-bektosjail-" + login + "-files.mount"
	h.sshdFails = true
	if _, err := sxCall(t, l, sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": "deploy", "dir": "public/uploads"}}); err == nil {
		t.Fatal("sshd hatası bildirilmeli")
	}
	if u := h.files["/etc/systemd/system/"+unit]; !strings.Contains(u, "What=/srv/sites/ornek.com/public\n") || strings.Contains(u, "uploads") {
		t.Fatalf("bağlama birimi eski klasöre dönmeli: %s", u)
	}
	if st := h.files[sftpxState+"/ornek.com.json"]; !strings.Contains(st, `"dir":"public"`) {
		t.Fatalf("durum eski klasörü göstermeli: %s", st)
	}
}

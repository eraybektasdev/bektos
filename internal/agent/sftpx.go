package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Additional SFTP accounts of a site (sftpx.* operations of Ext).
//
// How an account is built:
//   - a system login "<site id>_<name>" that shares the site user's uid and gid (useradd -o), so files it creates and
//     edits belong to the site exactly like the site's own;
//   - a chroot jail /var/lib/bektosjail/<login> (root-owned; sshd refuses a chroot path with a component that is not owned by root, which rules out /var/lib/bektos) whose only content is "files", a bind mount of one
//     folder of the site, kept by a systemd mount unit so it survives a reboot;
//   - an sshd Match block (ForceCommand internal-sftp, no shell, no forwarding) generated from the state file
//     /var/lib/bektos/sftp-accounts/<domain>.json, validated with sshd -t and rolled back on failure;
//   - a password (generated here, set through chpasswd on stdin, shown once) and/or a public key in the root-owned
//     key directory.
//
// The quota is checked, not enforced by the filesystem: all accounts of a site share one uid. A periodic check
// (sftpx.sweep) puts an account over its quota into "no writes, deleting allowed" mode and back.
const (
	sftpxState = "/var/lib/bektos/sftp-accounts"
	sftpxJail  = "/var/lib/bektosjail"
	sftpxConf  = "/etc/ssh/sshd_config.d/bektos-sftp-accounts.conf"
	// requests an over-quota account may not make; removing files stays possible so the space can be freed
	sftpxOverDeny = "write,mkdir," + sftpNoLinks + ",rename,setstat,fsetstat,extended"
)

type sftpxAcct struct {
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	ReadOnly    bool   `json:"read_only,omitempty"`
	QuotaMB     int    `json:"quota_mb,omitempty"`
	OverQuota   bool   `json:"over_quota,omitempty"`
	HasPassword bool   `json:"has_password,omitempty"`
	Created     string `json:"created,omitempty"`
}

type sftpxFile struct {
	Accounts []sftpxAcct `json:"accounts"`
}

func sftpxLogin(domain, name string) string { return ident(domain) + "_" + name }
func sftpxJailDir(login string) string      { return sftpxJail + "/" + login }

// systemdEscapePath is `systemd-escape --path`: the name a mount unit for that path must have.
func systemdEscapePath(p string) string {
	p = strings.Trim(path.Clean(p), "/")
	if p == "" || p == "." {
		return "-"
	}
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '/':
			b.WriteByte('-')
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == ':', c == '_', c == '.' && i > 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\x%02x", c)
		}
	}
	return b.String()
}

func sftpxUnit(login string) string {
	return systemdEscapePath(sftpxJailDir(login)+"/files") + ".mount"
}

func sftpxMountUnit(login, src string) string {
	return "[Unit]\nDescription=bektOS SFTP klasörü " + login + "\n\n[Mount]\nWhat=" + src + "\nWhere=" + sftpxJailDir(login) + "/files\nType=none\nOptions=bind\n\n[Install]\nWantedBy=multi-user.target\n"
}

func sftpxBlock(login string, a sftpxAcct) string {
	fc := "internal-sftp -d /files"
	switch {
	case a.ReadOnly:
		fc += " -R"
	case a.OverQuota:
		fc += " -P " + sftpxOverDeny
	default:
		// inside the chroot a link's target is still stored as written; Caddy resolves it against the real root
		fc += " -P " + sftpNoLinks
	}
	pw := "no"
	if a.HasPassword {
		pw = "yes"
	}
	return "Match User " + login + "\n" +
		"\tChrootDirectory " + sftpxJailDir(login) + "\n" +
		"\tForceCommand " + fc + "\n" +
		"\tAuthorizedKeysFile " + sftpKeysDir + "/%u\n" +
		"\tPasswordAuthentication " + pw + "\n" +
		"\tAllowTcpForwarding no\n\tAllowAgentForwarding no\n\tX11Forwarding no\n\tPermitTTY no\n\tPermitTunnel no\n"
}

// ---- state ----

func (l *Linux) sftpxLoad(ctx context.Context, domain string) []sftpxAcct {
	out, err := l.H.Run(ctx, "", "cat", "--", sftpxState+"/"+domain+".json")
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	var f sftpxFile
	if json.Unmarshal([]byte(out), &f) != nil {
		return nil
	}
	var ok []sftpxAcct
	for _, a := range f.Accounts { // a damaged file never produces an invalid login or path
		if _, e := sites.ValidateSFTPAccountName(a.Name); e != nil {
			continue
		}
		if _, e := sites.ValidateSFTPDir(a.Dir); e != nil {
			continue
		}
		ok = append(ok, a)
	}
	return ok
}

func (l *Linux) sftpxSave(ctx context.Context, domain string, accts []sftpxAcct) error {
	p := sftpxState + "/" + domain + ".json"
	if len(accts) == 0 {
		return l.H.Remove(p)
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", sftpxState); e != nil {
		return e
	}
	b, _ := json.Marshal(sftpxFile{Accounts: accts})
	return l.H.WriteFile(p, b, 0o600)
}

// sftpxAll reads every site's accounts.
func (l *Linux) sftpxAll(ctx context.Context) map[string][]sftpxAcct {
	all := map[string][]sftpxAcct{}
	out, _ := l.H.Run(ctx, "", "ls", "-1", sftpxState)
	for _, f := range strings.Fields(out) {
		d, ok := strings.CutSuffix(f, ".json")
		if !ok {
			continue
		}
		if d, e := sites.ValidateDomain(d); e == nil {
			if a := l.sftpxLoad(ctx, d); len(a) > 0 {
				all[d] = a
			}
		}
	}
	return all
}

// sftpxConfText is the drop-in the state files call for; "" when there is no account.
func (l *Linux) sftpxConfText(ctx context.Context) string {
	var logins []string
	byLogin := map[string]sftpxAcct{}
	for d, list := range l.sftpxAll(ctx) {
		for _, a := range list {
			lg := sftpxLogin(d, a.Name)
			logins = append(logins, lg)
			byLogin[lg] = a
		}
	}
	if len(logins) == 0 {
		return ""
	}
	sort.Strings(logins)
	var b strings.Builder
	b.WriteString("# bektOS tarafından üretilir; elle değiştirmeyin.\n")
	for _, lg := range logins {
		b.WriteString(sftpxBlock(lg, byLogin[lg]))
	}
	return b.String()
}

// sftpxApply rewrites the sshd drop-in from the state files, validates and reloads; a failure restores the old one.
func (l *Linux) sftpxApply(ctx context.Context) error {
	want := l.sftpxConfText(ctx)
	old, oldErr := l.H.Run(ctx, "", "cat", "--", sftpxConf)
	if want == "" {
		_ = l.H.Remove(sftpxConf)
	} else if e := l.H.WriteFile(sftpxConf, []byte(want), 0o644); e != nil {
		return e
	}
	rollback := func() {
		if oldErr == nil {
			_ = l.H.WriteFile(sftpxConf, []byte(withNewline(old)), 0o644)
		} else {
			_ = l.H.Remove(sftpxConf)
		}
	}
	if _, e := l.H.Run(ctx, "", "sshd", "-t"); e != nil {
		rollback()
		return fmt.Errorf("sshd ayarı geçersiz olurdu, geri alındı: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "reload", sshService()); e != nil {
		rollback()
		_, _ = l.H.Run(ctx, "", "systemctl", "reload", sshService())
		return fmt.Errorf("sshd yeniden yüklenemedi, geri alındı: %s", shortErr(e))
	}
	return nil
}

// sftpxKill ends the open sessions of one login. The pattern is anchored on sshd's process title, so only that
// login's sshd processes match; the site's own processes (same uid) are never touched.
func (l *Linux) sftpxKill(ctx context.Context, login string) {
	_, _ = l.H.Run(ctx, "", "pkill", "-f", "^sshd: "+login+"[ @]")
}

func (l *Linux) sftpxDu(ctx context.Context, src string) int64 {
	out, err := l.H.Run(ctx, "", "du", "-sk", "--", src)
	if err != nil && out == "" {
		return -1
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return -1
	}
	n, e := strconv.ParseInt(f[0], 10, 64)
	if e != nil {
		return -1
	}
	return n
}

// sftpxResolveDir returns the real path of a site folder; it must exist, be a folder and contain no symlink
// (the resolved path equals the written one), so the bind mount can only ever show the site's own files.
func (l *Linux) sftpxResolveDir(ctx context.Context, home, dir string) (string, error) {
	want := home + "/" + dir
	got, err := l.H.Run(ctx, "", "readlink", "-f", "--", want)
	if err != nil || strings.TrimSpace(got) != want {
		return "", fmt.Errorf("klasör bulunamadı ya da sembolik bağlantı içeriyor: %s", dir)
	}
	if _, e := l.H.Run(ctx, "", "test", "-d", want); e != nil {
		return "", fmt.Errorf("bu bir klasör değil: %s", dir)
	}
	return want, nil
}

func (l *Linux) sftpxReady(ctx context.Context) (installed bool, err error) {
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/sshd"); e != nil {
		return false, fmt.Errorf("sunucuda SSH (openssh-server) kurulu değil: apt install openssh-server")
	}
	if cfg, e := l.H.Run(ctx, "", "cat", "--", "/etc/ssh/sshd_config"); e != nil || !strings.Contains(cfg, "sshd_config.d") {
		return true, fmt.Errorf("sshd_config /etc/ssh/sshd_config.d/*.conf dosyalarını içermiyor; bu sunucuda SFTP otomatik ayarlanamaz")
	}
	return true, nil
}

func (l *Linux) sftpxInfo(ctx context.Context, domain, home string, a sftpxAcct, measure bool) sites.SFTPAccountInfo {
	login := sftpxLogin(domain, a.Name)
	info := sites.SFTPAccountInfo{Name: a.Name, User: login, Dir: a.Dir, ReadOnly: a.ReadOnly, QuotaMB: a.QuotaMB, UsedKB: -1,
		OverQuota: a.OverQuota, HasPassword: a.HasPassword, Created: a.Created}
	if _, e := l.H.Run(ctx, "", "test", "-f", sftpKeysDir+"/"+login); e == nil {
		info.HasKey = true
	}
	// Asked of systemd, not of the mount table: the agent runs in its own mount namespace (PrivateTmp) and may not see
	// mounts made after it started, while sshd and systemd (where the chroot is used) do.
	_, e := l.H.Run(ctx, "", "systemctl", "is-active", "--quiet", sftpxUnit(login))
	info.Mounted = e == nil
	if measure && a.QuotaMB > 0 {
		info.UsedKB = l.sftpxDu(ctx, home+"/"+a.Dir)
	}
	return info
}

// ---- operations ----

func (l *Linux) extSFTPX(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op == "sftpx.sweep" {
		return l.sftpxSweep()
	}
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return sites.ExtResult{}, err
	}
	unlock := l.lockSite(domain) // both locks; released early (idempotent), before the slow `du` of the answer
	defer unlock()
	ctx := context.Background()
	home := sitesRoot + "/" + domain
	if _, e := l.H.Run(ctx, "", "test", "-d", home); e != nil {
		return sites.ExtResult{}, fmt.Errorf("site bulunamadı")
	}
	res := sites.SFTPAccountsResult{Port: 22, Max: sites.MaxSFTPAccounts}
	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/sshd"); e == nil {
		res.SSHInstalled = true
	}
	if ps := l.sshPorts(ctx); len(ps) > 0 {
		res.Port = ps[0]
	}
	accts := l.sftpxLoad(ctx, domain)
	name := op.Str["name"]
	find := func() int {
		for i := range accts {
			if accts[i].Name == name {
				return i
			}
		}
		return -1
	}
	var steps []string
	var out *sftpxAcct

	switch op.Op {
	case "sftpx.list":
	case "sftpx.add":
		if err = l.guardSuspended(ctx, domain); err != nil {
			return sites.ExtResult{}, err
		}
		a, pw, e := l.sftpxAdd(ctx, domain, home, op, accts)
		if e != nil {
			return sites.ExtResult{}, e
		}
		accts = append(accts, a)
		out, res.Password = &a, pw
		steps = append(steps, "SFTP hesabı oluşturuldu: "+sftpxLogin(domain, a.Name))
	case "sftpx.update", "sftpx.password", "sftpx.key", "sftpx.keyclear", "sftpx.delete":
		i := find()
		if i < 0 {
			return sites.ExtResult{}, fmt.Errorf("SFTP hesabı bulunamadı: %s", name)
		}
		if op.Op != "sftpx.delete" && op.Op != "sftpx.keyclear" {
			if err = l.guardSuspended(ctx, domain); err != nil {
				return sites.ExtResult{}, err
			}
		}
		login := sftpxLogin(domain, name)
		switch op.Op {
		case "sftpx.delete":
			if e := l.sftpxDelete(ctx, domain, accts, i); e != nil {
				return sites.ExtResult{}, e
			}
			accts = append(accts[:i:i], accts[i+1:]...)
			steps = append(steps, "SFTP hesabı silindi: "+login)
		case "sftpx.password":
			if _, e := l.sftpxReady(ctx); e != nil {
				return sites.ExtResult{}, e
			}
			pw, e := randPassword(20)
			if e != nil {
				return sites.ExtResult{}, e
			}
			if _, e := l.H.Run(ctx, login+":"+pw+"\n", "chpasswd"); e != nil {
				return sites.ExtResult{}, fmt.Errorf("parola ayarlanamadı: %s", shortErr(e))
			}
			if !accts[i].HasPassword {
				accts[i].HasPassword = true
				if e := l.sftpxCommit(ctx, domain, accts); e != nil {
					accts[i].HasPassword = false
					return sites.ExtResult{}, e
				}
			}
			l.sftpxKill(ctx, login)
			res.Password = pw
			steps = append(steps, "parola yenilendi, açık oturumlar kapatıldı")
		case "sftpx.key":
			key, e := sites.NormalizePublicKey(op.Str["key"])
			if e != nil {
				return sites.ExtResult{}, e
			}
			if e := l.H.WriteFile(sftpKeysDir+"/"+login, []byte(key+"\n"), 0o644); e != nil {
				return sites.ExtResult{}, e
			}
			steps = append(steps, "anahtar kaydedildi")
		case "sftpx.keyclear":
			if !accts[i].HasPassword {
				return sites.ExtResult{}, fmt.Errorf("bu hesabın tek giriş yöntemi anahtar; önce parola tanımlayın ya da hesabı silin")
			}
			_ = l.H.Remove(sftpKeysDir + "/" + login)
			l.sftpxKill(ctx, login)
			steps = append(steps, "anahtar silindi")
		case "sftpx.update":
			if e := l.sftpxUpdate(ctx, domain, home, op, accts, i); e != nil {
				return sites.ExtResult{}, e
			}
			steps = append(steps, "hesap güncellendi")
		}
		if i < len(accts) && accts[i].Name == name {
			out = &accts[i]
		}
	default:
		return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
	}

	// the answer: every account with its live state; usage is measured only where a quota exists. State is saved by now,
	// so the lock is released first: `du` on a site with millions of files takes minutes and must not stall the agent.
	// Accounts sharing a folder are measured once.
	unlock()
	used := map[string]int64{}
	for _, a := range accts {
		info := l.sftpxInfo(ctx, domain, home, a, false)
		if a.QuotaMB > 0 {
			kb, ok := used[a.Dir]
			if !ok {
				kb = l.sftpxDu(ctx, home+"/"+a.Dir)
				used[a.Dir] = kb
			}
			info.UsedKB = kb
		}
		res.Accounts = append(res.Accounts, info)
		if out != nil && out.Name == a.Name {
			c := info
			res.Account = &c
		}
	}
	if res.Accounts == nil {
		res.Accounts = []sites.SFTPAccountInfo{}
	}
	if op.Op == "sftpx.list" {
		res.Dirs = l.sftpxSuggest(ctx, home)
	}
	return jsonResult(res, steps...)
}

// sftpxSuggest lists up to 60 folders (two levels, no hidden ones) the user can pick from.
func (l *Linux) sftpxSuggest(ctx context.Context, home string) []string {
	out, err := l.H.Run(ctx, "", "find", home, "-mindepth", "1", "-maxdepth", "2", "-type", "d", "!", "-name", ".*", "!", "-path", "*/.*", "-printf", "%P\\n")
	if err != nil && out == "" {
		return nil
	}
	var dirs []string
	for _, d := range strings.Split(out, "\n") {
		if _, e := sites.ValidateSFTPDir(d); e == nil {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	if len(dirs) > 60 {
		dirs = dirs[:60]
	}
	return dirs
}

// sftpxCommit saves the state and applies it to sshd.
func (l *Linux) sftpxCommit(ctx context.Context, domain string, accts []sftpxAcct) error {
	if e := l.sftpxSave(ctx, domain, accts); e != nil {
		return e
	}
	return l.sftpxApply(ctx)
}

func (l *Linux) sftpxAdd(ctx context.Context, domain, home string, op sites.ExtOp, accts []sftpxAcct) (a sftpxAcct, password string, err error) {
	name, err := sites.ValidateSFTPAccountName(op.Str["name"])
	if err != nil {
		return a, "", err
	}
	dir, err := sites.ValidateSFTPDir(op.Str["dir"])
	if err != nil {
		return a, "", err
	}
	quota := op.Num["quota_mb"]
	if err = sites.ValidateSFTPQuota(quota); err != nil {
		return a, "", err
	}
	auth := op.Str["auth"]
	if auth == "" {
		auth = "password"
	}
	if err = sites.ValidateSFTPAuth(auth); err != nil {
		return a, "", err
	}
	key := ""
	if auth != "password" {
		if key, err = sites.NormalizePublicKey(op.Str["key"]); err != nil {
			return a, "", err
		}
	}
	for _, x := range accts {
		if x.Name == name {
			return a, "", fmt.Errorf("bu adla bir hesap zaten var: %s", name)
		}
	}
	if len(accts) >= sites.MaxSFTPAccounts {
		return a, "", fmt.Errorf("bir sitede en fazla %d SFTP hesabı olabilir", sites.MaxSFTPAccounts)
	}
	if _, err = l.sftpxReady(ctx); err != nil {
		return a, "", err
	}
	src, err := l.sftpxResolveDir(ctx, home, dir)
	if err != nil {
		return a, "", err
	}
	id := ident(domain)
	login := sftpxLogin(domain, name)
	uid, e1 := l.H.Run(ctx, "", "id", "-u", id)
	gid, e2 := l.H.Run(ctx, "", "id", "-g", id)
	uid, gid = strings.TrimSpace(uid), strings.TrimSpace(gid)
	if e1 != nil || e2 != nil || !digitsOnly(uid) || !digitsOnly(gid) {
		return a, "", fmt.Errorf("site kullanıcısı bulunamadı")
	}

	var undo []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
	}()
	run := func(stdin, n string, args ...string) error { _, e := l.H.Run(ctx, stdin, n, args...); return e }
	jail := sftpxJailDir(login)
	for _, d := range []string{sftpxJail, jail, jail + "/files"} {
		if err = run("", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", d); err != nil {
			return a, "", err
		}
	}
	undo = append(undo, func() { _ = run("", "rmdir", jail+"/files"); _ = run("", "rmdir", jail) })

	if err = run("", "useradd", "-o", "-u", uid, "-g", gid, "-M", "-d", "/files", "-s", "/usr/sbin/nologin", "-c", "bektOS SFTP "+domain, login); err != nil {
		return a, "", fmt.Errorf("sistem kullanıcısı oluşturulamadı: %s", shortErr(err))
	}
	undo = append(undo, func() { _ = run("", "userdel", "-f", login) })

	if auth != "key" {
		if password, err = randPassword(20); err != nil {
			return a, "", err
		}
		if err = run(login+":"+password+"\n", "chpasswd"); err != nil {
			return a, "", fmt.Errorf("parola ayarlanamadı: %s", shortErr(err))
		}
	}
	if err = run("", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", sftpKeysDir); err != nil {
		return a, "", err
	}
	if key != "" {
		if err = l.H.WriteFile(sftpKeysDir+"/"+login, []byte(key+"\n"), 0o644); err != nil {
			return a, "", err
		}
		undo = append(undo, func() { _ = l.H.Remove(sftpKeysDir + "/" + login) })
	}

	unit := sftpxUnit(login)
	unitPath := "/etc/systemd/system/" + unit
	if err = l.H.WriteFile(unitPath, []byte(sftpxMountUnit(login, src)), 0o644); err != nil {
		return a, "", err
	}
	undo = append(undo, func() {
		_ = run("", "systemctl", "disable", "--now", unit)
		_ = l.H.Remove(unitPath)
		_ = run("", "systemctl", "daemon-reload")
	})
	if err = run("", "systemctl", "daemon-reload"); err != nil {
		return a, "", err
	}
	if err = run("", "systemctl", "enable", "--now", unit); err != nil {
		return a, "", fmt.Errorf("klasör bağlanamadı: %s", shortErr(err))
	}

	a = sftpxAcct{Name: name, Dir: dir, ReadOnly: op.Num["read_only"] == 1, QuotaMB: quota, HasPassword: auth != "key", Created: time.Now().UTC().Format("2006-01-02T15:04:05Z")}
	next := append(append([]sftpxAcct{}, accts...), a)
	if err = l.sftpxCommit(ctx, domain, next); err != nil {
		_ = l.sftpxSave(ctx, domain, accts)
		_ = l.sftpxApply(ctx)
		return a, "", err
	}
	return a, password, nil
}

func digitsOnly(s string) bool {
	if s == "" || len(s) > 10 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// sftpxUpdate changes folder, read-only flag and/or quota. Only the fields present in op are touched.
func (l *Linux) sftpxUpdate(ctx context.Context, domain, home string, op sites.ExtOp, accts []sftpxAcct, i int) error {
	old := accts[i]
	a := old
	login := sftpxLogin(domain, a.Name)
	if v, ok := op.Num["read_only"]; ok {
		a.ReadOnly = v == 1
	}
	if v, ok := op.Num["quota_mb"]; ok {
		if err := sites.ValidateSFTPQuota(v); err != nil {
			return err
		}
		a.QuotaMB = v
		if v == 0 {
			a.OverQuota = false
		}
	}
	remount := false
	var src string
	if d, ok := op.Str["dir"]; ok && d != old.Dir {
		dir, err := sites.ValidateSFTPDir(d)
		if err != nil {
			return err
		}
		if src, err = l.sftpxResolveDir(ctx, home, dir); err != nil {
			return err
		}
		a.Dir, remount = dir, true
	}
	unit, unitPath := sftpxUnit(login), "/etc/systemd/system/"+sftpxUnit(login)
	var restore func() // klasör değişiminde bağlamayı eskisine döndürür (commit başarısız olursa da çağrılır)
	if remount {
		if err := l.H.WriteFile(unitPath, []byte(sftpxMountUnit(login, src)), 0o644); err != nil {
			return err
		}
		restore = func() {
			_ = l.H.WriteFile(unitPath, []byte(sftpxMountUnit(login, home+"/"+old.Dir)), 0o644)
			_, _ = l.H.Run(ctx, "", "systemctl", "daemon-reload")
			_, _ = l.H.Run(ctx, "", "systemctl", "restart", unit)
		}
		l.sftpxKill(ctx, login)
		_, _ = l.H.Run(ctx, "", "systemctl", "daemon-reload")
		if _, e := l.H.Run(ctx, "", "systemctl", "restart", unit); e != nil {
			restore()
			return fmt.Errorf("klasör yeniden bağlanamadı, eskisi korundu: %s", shortErr(e))
		}
	}
	next := append([]sftpxAcct{}, accts...)
	next[i] = a
	if err := l.sftpxCommit(ctx, domain, next); err != nil {
		_ = l.sftpxSave(ctx, domain, accts)
		_ = l.sftpxApply(ctx)
		if restore != nil {
			restore() // durum ve sshd eski haline döndü; bağlama birimi ve canlı bağlama da dönmeli
		}
		return err
	}
	accts[i] = a
	if a.ReadOnly != old.ReadOnly || a.Dir != old.Dir {
		l.sftpxKill(ctx, login) // open sessions would keep the old rules until they reconnect
	}
	return nil
}

// sftpxDelete removes one account completely. Nothing here ever removes files inside the mounted site folder:
// only rmdir (which cannot delete content) touches the jail.
func (l *Linux) sftpxDelete(ctx context.Context, domain string, accts []sftpxAcct, i int) error {
	login := sftpxLogin(domain, accts[i].Name)
	next := append(append([]sftpxAcct{}, accts[:i]...), accts[i+1:]...)
	if err := l.sftpxCommit(ctx, domain, next); err != nil { // no new logins from here on
		_ = l.sftpxSave(ctx, domain, accts)
		_ = l.sftpxApply(ctx)
		return err
	}
	l.sftpxCleanup(ctx, login)
	return nil
}

// sftpxCleanup removes the login, mount, jail and key of one account (best effort, every step independent).
func (l *Linux) sftpxCleanup(ctx context.Context, login string) {
	l.sftpxKill(ctx, login)
	unit := sftpxUnit(login)
	_, _ = l.H.Run(ctx, "", "systemctl", "disable", "--now", unit)
	if _, e := l.H.Run(ctx, "", "mountpoint", "-q", sftpxJailDir(login)+"/files"); e == nil {
		_, _ = l.H.Run(ctx, "", "umount", "-l", sftpxJailDir(login)+"/files")
	}
	_ = l.H.Remove("/etc/systemd/system/" + unit)
	_, _ = l.H.Run(ctx, "", "systemctl", "daemon-reload")
	_, _ = l.H.Run(ctx, "", "rmdir", sftpxJailDir(login)+"/files")
	_, _ = l.H.Run(ctx, "", "rmdir", sftpxJailDir(login))
	_ = l.H.Remove(sftpKeysDir + "/" + login)
	_, _ = l.H.Run(ctx, "", "userdel", "-f", login) // -f: the site's own processes share the uid and would make userdel refuse
}

var sftpLoginRe = regexp.MustCompile(`^w[0-9a-f]{11}_[a-z][a-z0-9]{1,11}$`)

// sftpPurgeSite removes everything SFTP-related of a site that is being deleted: the additional accounts and the
// main login's marker. Caller holds l.mu; runs before the site user is deleted.
func (l *Linux) sftpPurgeSite(ctx context.Context, domain string) {
	if out, _ := l.H.Run(ctx, "", "ls", "-1", sftpxState); strings.Contains("\n"+out+"\n", "\n"+domain+".json\n") {
		for _, a := range l.sftpxLoad(ctx, domain) {
			login := sftpxLogin(domain, a.Name)
			if sftpLoginRe.MatchString(login) {
				l.sftpxCleanup(ctx, login)
			}
		}
		_ = l.H.Remove(sftpxState + "/" + domain + ".json")
		_ = l.sftpxApply(ctx)
	}
	if out, _ := l.H.Run(ctx, "", "ls", "-1", sftpState); strings.Contains("\n"+out+"\n", "\n"+domain+"\n") {
		_ = l.H.Remove(sftpState + "/" + domain)
		_ = l.H.Remove(sftpKeysDir + "/" + ident(domain))
		_ = l.sftpApply(ctx)
	}
}

// sftpxSweep compares the usage of every account that has a quota with its limit and switches accounts between
// normal and "no writes" mode. Returns the accounts that crossed the limit in either direction.
func (l *Linux) sftpxSweep() (sites.ExtResult, error) {
	ctx := context.Background()
	// `du` runs first, without the agent lock (it can take minutes per folder); the state is read again under the lock
	// and only accounts still present with the same folder take the measurement.
	measured := map[string]int64{}
	for domain, accts := range l.sftpxAll(ctx) {
		for _, a := range accts {
			p := sitesRoot + "/" + domain + "/" + a.Dir
			if _, done := measured[p]; a.QuotaMB > 0 && !done {
				measured[p] = l.sftpxDu(ctx, p)
			}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	events := []sites.SFTPQuotaEvent{}
	changed := false
	// Kaydedilen durum sshd'ye uygulanamazsa (kaydetme ya da sshd -t/reload hatası) eski hâl geri yazılır:
	// aksi halde kayıt "aşıldı" derken sshd yazmaya izin vermeyi sürdürür ve sonraki tarama
	// kayıtlı değer hesaplananla aynı olduğu için bunu bir daha düzeltmezdi.
	saved := map[string][]sftpxAcct{} // alan adı -> değişmeden önceki hesaplar
	revert := func() {
		for d, old := range saved {
			_ = l.sftpxSave(ctx, d, old)
		}
	}
	for domain, accts := range l.sftpxAll(ctx) {
		dirty := false
		before := append([]sftpxAcct(nil), accts...)
		for i := range accts {
			a := &accts[i]
			if a.QuotaMB <= 0 {
				continue
			}
			kb, ok := measured[sitesRoot+"/"+domain+"/"+a.Dir]
			if !ok || kb < 0 {
				continue
			}
			over := kb >= int64(a.QuotaMB)*1024
			if over == a.OverQuota {
				continue
			}
			a.OverQuota, dirty = over, true
			events = append(events, sites.SFTPQuotaEvent{Domain: domain, Name: a.Name, Over: over, UsedMB: kb / 1024, QuotaMB: a.QuotaMB})
		}
		if dirty {
			saved[domain] = before
			if err := l.sftpxSave(ctx, domain, accts); err != nil {
				revert()
				return sites.ExtResult{}, err
			}
			changed = true
		}
	}
	if changed {
		if err := l.sftpxApply(ctx); err != nil {
			revert() // sftpxApply sshd yapılandırmasını kendisi eski haline getirdi
			return sites.ExtResult{}, err
		}
		for _, e := range events {
			l.sftpxKill(ctx, sftpxLogin(e.Domain, e.Name)) // the new mode applies to the next connection
		}
	}
	// drop-ins written by an older agent (e.g. still allowing links) are brought up to date here
	l.sftpReconcile(ctx)
	return jsonResult(events)
}

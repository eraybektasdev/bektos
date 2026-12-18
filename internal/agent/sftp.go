package agent

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	sftpState   = "/var/lib/bektos/sftp"                    // root-only: one marker file per enabled site (source of truth)
	sftpConf    = "/etc/ssh/sshd_config.d/bektos-sftp.conf" // generated from the markers
	sftpKeysDir = "/etc/ssh/bektos-keys"                    // root-owned, so a site user cannot add keys for itself
)

// sftpNoLinks: SFTP requests no bektOS login may make. A link placed in public/ is served by Caddy, which follows
// links with its own rights (read on every site's public/, its TLS keys, /etc/caddy/sites); so a tenant could publish
// another tenant's files or Caddy's private keys through a link it created over SFTP. The names are the request names
// of OpenSSH's sftp-server (`sftp-server -Q requests`: "symlink" is SSH2_FXP_SYMLINK, "hardlink" is
// hardlink@openssh.com). sftp-server accepts -P only once, so every deny list must include these.
const sftpNoLinks = "symlink,hardlink"

// sftpBlock is the Match block of a site's main login. With chroot the session is confined to /srv/sites (root-owned,
// which sshd requires of every component of a chroot path) and starts in the site's own folder: the login sees no
// /etc, /proc or /tmp, and the other sites' folders belong to other users. There is deliberately no bind mount or
// per-site jail, so no flow that recreates the site folder can leave a stale mount behind.
func sftpBlock(user, domain string, chroot bool) string {
	fc := "internal-sftp -P " + sftpNoLinks
	jail := ""
	if chroot {
		fc = "internal-sftp -d /" + domain + " -P " + sftpNoLinks
		jail = "\tChrootDirectory " + sitesRoot + "\n"
	}
	return "Match User " + user + "\n" + jail +
		"\tForceCommand " + fc + "\n" +
		"\tAuthorizedKeysFile " + sftpKeysDir + "/%u\n" +
		"\tPasswordAuthentication yes\n" +
		"\tAllowTcpForwarding no\n\tAllowAgentForwarding no\n\tX11Forwarding no\n\tPermitTTY no\n\tPermitTunnel no\n"
}

// randPassword returns an n-character password from an unambiguous alphabet; like randHex it returns an error (never
// panics) when the system random source fails.
func randPassword(n int) (string, error) {
	const alpha = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		x, err := rand.Int(randSource, big.NewInt(int64(len(alpha))))
		if err != nil {
			return "", fmt.Errorf("rastgele parola üretilemedi: %w", err)
		}
		b[i] = alpha[x.Int64()]
	}
	return string(b), nil
}

// SFTP gives a site's system user an SFTP-only login: no shell, no tunnels, a forced internal-sftp.
// Keys live in a root-owned directory; the password is generated here and shown once.
func (l *Linux) SFTP(domain string, op sites.SFTPOp) (res sites.SFTPResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	marker := sftpState + "/" + domain
	add := func(m string) { res.Steps = append(res.Steps, m) }

	if _, e := l.H.Run(ctx, "", "test", "-x", "/usr/sbin/sshd"); e == nil {
		res.SSHInstalled = true
	}
	if _, e := l.H.Run(ctx, "", "test", "-d", sitesRoot+"/"+domain); e != nil {
		return res, fmt.Errorf("site bulunamadı")
	}
	on := func() bool { _, e := l.H.Run(ctx, "", "test", "-f", marker); return e == nil }
	inJail := func() bool { return l.sftpChrootOn(ctx, domain) }

	switch op.Op {
	case "status":
	case "enable", "reset_password":
		if !res.SSHInstalled {
			return res, fmt.Errorf("sunucuda SSH (openssh-server) kurulu değil: apt install openssh-server")
		}
		if op.Op == "reset_password" && !on() {
			return res, fmt.Errorf("SFTP bu site için kapalı")
		}
		if cfg, e := l.H.Run(ctx, "", "cat", "--", "/etc/ssh/sshd_config"); e != nil || !strings.Contains(cfg, "sshd_config.d") {
			return res, fmt.Errorf("sshd_config /etc/ssh/sshd_config.d/*.conf dosyalarını içermiyor; bu sunucuda SFTP otomatik ayarlanamaz")
		}
		pw, e := randPassword(20)
		if e != nil {
			return res, e
		}
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", sftpState); e != nil {
			return res, e
		}
		if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", sftpKeysDir); e != nil {
			return res, e
		}
		if _, e := l.H.Run(ctx, id+":"+pw+"\n", "chpasswd"); e != nil {
			return res, fmt.Errorf("parola ayarlanamadı: %s", shortErr(e))
		}
		wasOn := on()
		if !wasOn {
			if e := l.H.WriteFile(marker, []byte(sftpMarker(id, false)), 0o600); e != nil {
				return res, e
			}
			if e := l.sftpApply(ctx); e != nil {
				_ = l.H.Remove(marker)
				_, _ = l.H.Run(ctx, "", "passwd", "-l", id)
				_ = l.sftpApply(ctx)
				return res, e
			}
			add("SFTP açıldı")
		} else {
			add("parola yenilendi")
		}
		res.Password = pw
	case "disable":
		if !on() {
			return res, fmt.Errorf("SFTP zaten kapalı")
		}
		_ = l.H.Remove(marker)
		_ = l.H.Remove(sftpKeysDir + "/" + id)
		_, _ = l.H.Run(ctx, "", "passwd", "-l", id)
		if e := l.sftpApply(ctx); e != nil {
			return res, e
		}
		add("SFTP kapatıldı, parola ve anahtar silindi")
	case "chroot_on", "chroot_off":
		if !on() {
			return res, fmt.Errorf("önce SFTP'yi açın")
		}
		want := op.Op == "chroot_on"
		if want == inJail() {
			return res, fmt.Errorf("site klasörüne kilitleme zaten %s", map[bool]string{true: "açık", false: "kapalı"}[want])
		}
		if want {
			if e := l.sftpChrootReady(ctx); e != nil {
				return res, e
			}
		}
		if e := l.H.WriteFile(marker, []byte(sftpMarker(id, want)), 0o600); e != nil {
			return res, e
		}
		if e := l.sftpApply(ctx); e != nil {
			_ = l.H.WriteFile(marker, []byte(sftpMarker(id, !want)), 0o600)
			_ = l.sftpApply(ctx)
			return res, e
		}
		if want {
			add("SFTP oturumu site klasörüne kilitlendi (sonraki bağlantıdan itibaren)")
		} else {
			add("SFTP oturumu site klasörüne kilitli değil (sonraki bağlantıdan itibaren)")
		}
	case "set_key":
		if !on() {
			return res, fmt.Errorf("önce SFTP'yi açın")
		}
		key, e := sites.NormalizePublicKey(op.Key)
		if e != nil {
			return res, e
		}
		if e := l.H.WriteFile(sftpKeysDir+"/"+id, []byte(key+"\n"), 0o644); e != nil {
			return res, e
		}
		add("anahtar kaydedildi")
	case "clear_key":
		_ = l.H.Remove(sftpKeysDir + "/" + id)
		add("anahtar silindi")
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}

	res.Enabled = on()
	if res.Enabled {
		res.User = id
		res.Chroot = inJail()
	}
	_, e := l.H.Run(ctx, "", "test", "-f", sftpKeysDir+"/"+id)
	res.HasKey = res.Enabled && e == nil
	res.Port = 22
	if ps := l.sshPorts(ctx); len(ps) > 0 {
		res.Port = ps[0]
	}
	return res, nil
}

// sftpApply regenerates the sshd drop-in from the markers, validates it and reloads sshd; on any failure the
// previous drop-in is restored, so a mistake cannot lock the admin out.
func (l *Linux) sftpApply(ctx context.Context) error {
	want := l.sftpConfText(ctx)
	old, hadOld := l.H.Run(ctx, "", "cat", "--", sftpConf)
	if want == "" {
		_ = l.H.Remove(sftpConf)
	} else if e := l.H.WriteFile(sftpConf, []byte(want), 0o644); e != nil {
		return e
	}
	rollback := func() {
		if hadOld == nil {
			_ = l.H.WriteFile(sftpConf, []byte(withNewline(old)), 0o644)
		} else {
			_ = l.H.Remove(sftpConf)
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

// sftpConfText is the drop-in the markers call for; "" when no site has SFTP on.
func (l *Linux) sftpConfText(ctx context.Context) string {
	out, _ := l.H.Run(ctx, "", "ls", "-1", sftpState)
	var doms []string
	for _, f := range strings.Fields(out) {
		if d, e := sites.ValidateDomain(f); e == nil {
			doms = append(doms, d)
		}
	}
	if len(doms) == 0 {
		return ""
	}
	sort.Slice(doms, func(i, j int) bool { return ident(doms[i]) < ident(doms[j]) })
	var b strings.Builder
	b.WriteString("# bektOS tarafından üretilir; elle değiştirmeyin.\n")
	for _, d := range doms {
		b.WriteString(sftpBlock(ident(d), d, l.sftpChrootOn(ctx, d)))
	}
	return b.String()
}

// sftpMarker is the content of a site's marker file: its login, plus "chroot" when the session is confined.
func sftpMarker(id string, chroot bool) string {
	if chroot {
		return id + "\nchroot\n"
	}
	return id + "\n"
}

// sftpChrootOn reads the chroot flag from the site's marker. An unreadable marker means "not confined" (the login
// stays what it was before the flag existed).
func (l *Linux) sftpChrootOn(ctx context.Context, domain string) bool {
	out, err := l.H.Run(ctx, "", "cat", "--", sftpState+"/"+domain)
	if err != nil {
		return false
	}
	for _, line := range strings.Fields(out) {
		if line == "chroot" {
			return true
		}
	}
	return false
}

// sftpChrootReady checks what sshd demands of a chroot path: every component owned by root and not writable by group
// or others. sshd -t cannot see this (the check happens at login), so a wrong mode would lock the site out of SFTP.
func (l *Linux) sftpChrootReady(ctx context.Context) error {
	out, err := l.H.Run(ctx, "", "stat", "-c", "%u %a %n", "/", "/srv", sitesRoot)
	if err != nil {
		return fmt.Errorf("klasör izinleri okunamadı: %s", shortErr(err))
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		mode, e := strconv.ParseUint(f[1], 8, 32)
		if e != nil || f[0] != "0" || mode&0o022 != 0 {
			return fmt.Errorf("%s klasörü root'a ait olmalı ve grup/diğer tarafından yazılamamalı (sshd chroot koşulu); şu an: sahip %s, izin %s", f[2], f[0], f[1])
		}
		n++
	}
	if n != 3 {
		return fmt.Errorf("klasör izinleri doğrulanamadı")
	}
	return nil
}

// sftpReconcile rewrites a drop-in that differs from what the current code generates (e.g. one written by an older
// agent without the link ban). Called from the periodic sweep, so an upgrade takes effect without touching a site.
// An unreadable drop-in with nothing to generate is left alone; any change goes through the validate/rollback path.
func (l *Linux) sftpReconcile(ctx context.Context) {
	cur, err := l.H.Run(ctx, "", "cat", "--", sftpConf)
	if err != nil {
		cur = ""
	}
	if !sameDropIn(cur, l.sftpConfText(ctx)) {
		_ = l.sftpApply(ctx)
	}
	cur, err = l.H.Run(ctx, "", "cat", "--", sftpxConf)
	if err != nil {
		cur = ""
	}
	if !sameDropIn(cur, l.sftpxConfText(ctx)) {
		_ = l.sftpxApply(ctx)
	}
}

// sameDropIn compares a drop-in as read back through Host.Run with the text the code generates. OSHost.Run trims the
// output (TrimSpace), the generated text ends with a newline: a plain == made every drop-in look outdated, so each
// sweep rewrote it and reloaded sshd for nothing. Both sides are trimmed here.
func sameDropIn(read, want string) bool { return strings.TrimSpace(read) == strings.TrimSpace(want) }

// withNewline gives text read through Run (trimmed) its final newline back, so a rolled-back file is byte-for-byte
// what a drop-in written by sftpApply looks like.
func withNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

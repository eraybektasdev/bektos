package agent

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	sftpState   = "/var/lib/bektos/sftp"                    // root-only: one marker file per enabled site (source of truth)
	sftpConf    = "/etc/ssh/sshd_config.d/bektos-sftp.conf" // generated from the markers
	sftpKeysDir = "/etc/ssh/bektos-keys"                    // root-owned, so a site user cannot add keys for itself
)

func sftpBlock(user string) string {
	return "Match User " + user + "\n" +
		"\tForceCommand internal-sftp\n" +
		"\tAuthorizedKeysFile " + sftpKeysDir + "/%u\n" +
		"\tPasswordAuthentication yes\n" +
		"\tAllowTcpForwarding no\n\tAllowAgentForwarding no\n\tX11Forwarding no\n\tPermitTTY no\n\tPermitTunnel no\n"
}

func randPassword(n int) string {
	const alpha = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		x, err := rand.Int(rand.Reader, big.NewInt(int64(len(alpha))))
		if err != nil {
			panic(err)
		}
		b[i] = alpha[x.Int64()]
	}
	return string(b)
}

// SFTP gives a site's system user an SFTP-only login: no shell, no tunnels, a forced internal-sftp.
// Keys live in a root-owned directory; the password is generated here and shown once.
func (l *Linux) SFTP(domain string, op sites.SFTPOp) (res sites.SFTPResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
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
		pw := randPassword(20)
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
			if e := l.H.WriteFile(marker, []byte(id+"\n"), 0o600); e != nil {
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
	out, _ := l.H.Run(ctx, "", "ls", "-1", sftpState)
	var users []string
	for _, f := range strings.Fields(out) {
		if d, e := sites.ValidateDomain(f); e == nil {
			users = append(users, ident(d))
		}
	}
	sort.Strings(users)
	old, hadOld := l.H.Run(ctx, "", "cat", "--", sftpConf)
	if len(users) == 0 {
		_ = l.H.Remove(sftpConf)
	} else {
		var b strings.Builder
		b.WriteString("# bektOS tarafından üretilir; elle değiştirmeyin.\n")
		for _, u := range users {
			b.WriteString(sftpBlock(u))
		}
		if e := l.H.WriteFile(sftpConf, []byte(b.String()), 0o644); e != nil {
			return e
		}
	}
	rollback := func() {
		if hadOld == nil {
			_ = l.H.WriteFile(sftpConf, []byte(old), 0o644)
		} else {
			_ = l.H.Remove(sftpConf)
		}
	}
	if _, e := l.H.Run(ctx, "", "sshd", "-t"); e != nil {
		rollback()
		return fmt.Errorf("sshd ayarı geçersiz olurdu, geri alındı: %s", shortErr(e))
	}
	if _, e := l.H.Run(ctx, "", "systemctl", "reload", "ssh"); e != nil {
		rollback()
		_, _ = l.H.Run(ctx, "", "systemctl", "reload", "ssh")
		return fmt.Errorf("sshd yeniden yüklenemedi, geri alındı: %s", shortErr(e))
	}
	return nil
}

package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

type sftpHost struct {
	*fakeHost
	noSSH     bool
	sshdFails bool
	noInclude bool
	markers   map[string]bool
	statOut   string // answer to `stat -c "%u %a %n" / /srv /srv/sites`; "" = a correct root-owned layout
}

func (s *sftpHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	s.fakeHost.cmds = append(s.fakeHost.cmds, c)
	s.fakeHost.stdins = append(s.fakeHost.stdins, stdin)
	switch name {
	case "test":
		p := args[len(args)-1]
		if args[0] == "-x" {
			if s.noSSH {
				return "", errNo
			}
			return "", nil
		}
		if args[0] == "-d" {
			return "", nil
		}
		if _, ok := s.files[p]; !ok {
			return "", errNo
		}
		return "", nil
	case "cat":
		p := args[len(args)-1]
		if p == "/etc/ssh/sshd_config" {
			if s.noInclude {
				return "Port 22\n", nil
			}
			return "Include /etc/ssh/sshd_config.d/*.conf\nPort 22\n", nil
		}
		if v, ok := s.files[p]; ok {
			return v, nil
		}
		return "", errNo
	case "ls":
		var out []string
		for p := range s.files {
			if strings.HasPrefix(p, sftpState+"/") {
				out = append(out, strings.TrimPrefix(p, sftpState+"/"))
			}
		}
		return strings.Join(out, "\n"), nil
	case "stat":
		if s.statOut != "" {
			return s.statOut, nil
		}
		return "0 755 /\n0 755 /srv\n0 755 /srv/sites", nil
	case "sshd":
		if s.sshdFails {
			return "", errString("bad config")
		}
		return "", nil
	}
	return s.fakeHost.Run(ctx, stdin, name, args...)
}

func (s *sftpHost) Remove(p string) error {
	delete(s.files, p)
	return s.fakeHost.Remove(p)
}

func newSFTP() (*Linux, *sftpHost) {
	h := &sftpHost{fakeHost: newFake()}
	return &Linux{H: h}, h
}

const goodKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl ali@laptop"

func TestSFTPEnableKeyDisable(t *testing.T) {
	l, h := newSFTP()
	id := ident("ornek.com")
	res, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"})
	if err != nil || !res.Enabled || res.User != id || len(res.Password) != 20 {
		t.Fatalf("%v %+v", err, res)
	}
	conf := h.files[sftpConf]
	for _, want := range []string{"Match User " + id, "ForceCommand internal-sftp", "PermitTTY no", "AllowTcpForwarding no", "AuthorizedKeysFile /etc/ssh/bektos-keys/%u"} {
		if !strings.Contains(conf, want) {
			t.Fatalf("%q yok:\n%s", want, conf)
		}
	}
	// the password goes through stdin, never argv
	if strings.Contains(strings.Join(h.cmds, "\n"), res.Password) {
		t.Fatal("parola komut satırında")
	}
	if !h.has("sshd -t") || !h.has("systemctl reload ssh") {
		t.Fatalf("%v", h.cmds)
	}
	foundStdin := false
	for _, s := range h.stdins {
		if s == id+":"+res.Password+"\n" {
			foundStdin = true
		}
	}
	if !foundStdin {
		t.Fatal("chpasswd stdin")
	}
	// status does not leak the password; key can be set
	if res, _ = l.SFTP("ornek.com", sites.SFTPOp{Op: "status"}); res.Password != "" || !res.Enabled {
		t.Fatalf("%+v", res)
	}
	for _, bad := range []string{"", "ssh-rsa", `command="rm -rf /" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl`, goodKey + "\nssh-ed25519 AAAA", "ssh-dss AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9", "ssh-ed25519 not base64!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!"} {
		if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "set_key", Key: bad}); err == nil {
			t.Errorf("anahtar kabul edildi: %q", bad)
		}
	}
	if res, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "set_key", Key: goodKey}); err != nil || !res.HasKey {
		t.Fatalf("%v %+v", err, res)
	}
	if h.files[sftpKeysDir+"/"+id] != goodKey+"\n" || h.modes[sftpKeysDir+"/"+id] != 0o644 {
		t.Fatalf("anahtar dosyası: %q", h.files[sftpKeysDir+"/"+id])
	}
	// reset gives a new password and keeps the block
	r2, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "reset_password"})
	if err != nil || r2.Password == "" || strings.Count(h.files[sftpConf], "Match User") != 1 {
		t.Fatalf("%v", err)
	}
	// disable removes block, key and locks the account
	if res, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "disable"}); err != nil || res.Enabled {
		t.Fatalf("%v", err)
	}
	if _, ok := h.files[sftpConf]; ok || h.files[sftpKeysDir+"/"+id] != "" || !h.has("passwd -l "+id) {
		t.Fatal("kapatma eksik")
	}
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "set_key", Key: goodKey}); err == nil {
		t.Fatal("kapalıyken anahtar eklenememeli")
	}
}

func TestSFTPRefusals(t *testing.T) {
	l, h := newSFTP()
	h.noSSH = true
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err == nil || !strings.Contains(err.Error(), "openssh") {
		t.Fatalf("%v", err)
	}
	h.noSSH, h.noInclude = false, true
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err == nil {
		t.Fatal("Include yokken kurulmamalı")
	}
	h.noInclude, h.sshdFails = false, true
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err == nil {
		t.Fatal("sshd -t başarısızsa hata")
	}
	if _, ok := h.files[sftpConf]; ok || h.files[sftpState+"/ornek.com"] != "" {
		t.Fatal("başarısız kurulum geri alınmalı")
	}
	if _, err := l.SFTP("../x", sites.SFTPOp{Op: "status"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
}

// A link made over SFTP is served by Caddy with Caddy's rights (other sites' files, its TLS keys), so the main
// login must refuse link requests. sftp-server takes -P once: the flag has to carry the whole list.
func TestSFTPMainLoginDeniesLinks(t *testing.T) {
	blk := sftpBlock("w0abc", "ornek.com", false)
	want := "\tForceCommand internal-sftp -P symlink,hardlink\n"
	if !strings.Contains(blk, want) || strings.Count(blk, "-P") != 1 {
		t.Fatalf("ana giriş bağ oluşturmayı yasaklamıyor:\n%s", blk)
	}
	l, h := newSFTP()
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files[sftpConf], want) {
		t.Fatalf("üretilen sshd ayarında yok:\n%s", h.files[sftpConf])
	}
}

// An upgrade must not leave an older agent's drop-in (links allowed) in place until each site is touched: the
// periodic sweep rewrites a differing drop-in through the validated apply path and leaves a current one alone.
func TestSFTPReconcileLegacyDropIns(t *testing.T) {
	l, h := sxLinux()
	id := ident("ornek.com")
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	h.files[sftpState+"/ornek.com"] = id + "\n"
	legacyMain := "# bektOS tarafından üretilir; elle değiştirmeyin.\nMatch User " + id + "\n\tForceCommand internal-sftp\n\tPasswordAuthentication yes\n"
	h.files[sftpConf] = legacyMain
	h.files[sftpxConf] = strings.ReplaceAll(h.files[sftpxConf], " -P "+sftpNoLinks, "")
	if strings.Contains(h.files[sftpxConf], "-P") {
		t.Fatal("test kurulumu: eski ek hesap ayarı hazırlanamadı")
	}
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files[sftpConf], "internal-sftp -P "+sftpNoLinks+"\n") {
		t.Fatalf("ana giriş ayarı güncellenmedi:\n%s", h.files[sftpConf])
	}
	if !strings.Contains(h.files[sftpxConf], "internal-sftp -d /files -P "+sftpNoLinks+"\n") {
		t.Fatalf("ek hesap ayarı güncellenmedi:\n%s", h.files[sftpxConf])
	}
	if !h.has("sshd -t") {
		t.Fatal("yeni ayar sshd -t ile doğrulanmadı")
	}
	// up to date: a second sweep changes nothing and does not touch sshd
	h.cmds = nil
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
		t.Fatal(err)
	}
	if h.has("sshd -t") || h.has("reload") {
		t.Fatalf("güncel ayar yeniden uygulandı: %v", h.cmds)
	}
	// a drop-in the new code would not write (no site has SFTP on) is removed
	delete(h.files, sftpState+"/ornek.com")
	h.files[sftpConf] = legacyMain
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.files[sftpConf]; ok {
		t.Fatal("işaretsiz eski ana giriş ayarı kaldırılmadı")
	}
}

// sxTrimHost behaves like the real OSHost.Run: the output of a command is strings.TrimSpace'd. The plain sxHost hands
// `cat` output back untouched, which hid that the generated drop-ins (they end in "\n") never compared equal to what
// was read back, so every sweep rewrote them and reloaded sshd.
type sxTrimHost struct{ *sxHost }

func (h sxTrimHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	out, err := h.sxHost.Run(ctx, stdin, name, args...)
	return strings.TrimSpace(out), err
}

func TestSFTPReconcileIsQuietWithTrimmedRun(t *testing.T) {
	h := newSX()
	l := &Linux{H: sxTrimHost{h}}
	if _, err := sxCall(t, l, sxAdd("deploy", "public", nil, nil)); err != nil {
		t.Fatal(err)
	}
	h.files[sftpState+"/ornek.com"] = ident("ornek.com") + "\n"
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil { // writes the main drop-in the first time
		t.Fatal(err)
	}
	if !strings.HasSuffix(h.files[sftpConf], "\n") || !strings.HasSuffix(h.files[sftpxConf], "\n") {
		t.Fatal("test kurulumu: üretilen ayarlar yeni satırla bitmiyor")
	}
	h.cmds = nil
	for i := 0; i < 3; i++ {
		if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
			t.Fatal(err)
		}
	}
	if h.has("sshd -t") || h.has("reload") {
		t.Fatalf("güncel ayar her taramada yeniden uygulandı: %v", h.cmds)
	}
	// a drop-in that really differs is still rewritten
	h.files[sftpConf] = strings.Replace(h.files[sftpConf], " -P "+sftpNoLinks, "", 1)
	if _, err := l.Ext(sites.ExtOp{Op: "sftpx.sweep"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.files[sftpConf], " -P "+sftpNoLinks) || !h.has("sshd -t") {
		t.Fatalf("eski ayar yenilenmedi: %s", h.files[sftpConf])
	}
}

func TestSFTPRollbackKeepsTrailingNewline(t *testing.T) {
	h := newSX()
	l := &Linux{H: sxTrimHost{h}}
	h.files[sftpState+"/ornek.com"] = ident("ornek.com") + "\n"
	old := "# eski\nMatch User x\n\tForceCommand internal-sftp\n"
	h.files[sftpConf] = old
	h.sshdFails = true
	if err := l.sftpApply(context.Background()); err == nil {
		t.Fatal("geçersiz sshd ayarı hata vermedi")
	}
	if h.files[sftpConf] != old {
		t.Fatalf("geri alınan ayar değişti: %q", h.files[sftpConf])
	}
}

func TestSFTPChrootBlock(t *testing.T) {
	on := sftpBlock("w0abc", "ornek.com", true)
	for _, want := range []string{"\tChrootDirectory /srv/sites\n", "\tForceCommand internal-sftp -d /ornek.com -P symlink,hardlink\n"} {
		if !strings.Contains(on, want) {
			t.Fatalf("%q yok:\n%s", want, on)
		}
	}
	if strings.Count(on, "-P") != 1 {
		t.Fatalf("-P bir kez verilmeli:\n%s", on)
	}
	if off := sftpBlock("w0abc", "ornek.com", false); strings.Contains(off, "ChrootDirectory") || strings.Contains(off, " -d ") {
		t.Fatalf("kilitsiz blokta chroot var:\n%s", off)
	}
}

func TestSFTPChrootToggle(t *testing.T) {
	l, h := newSFTP()
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"}); err == nil {
		t.Fatal("SFTP kapalıyken kilitleme açılmamalı")
	}
	res, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"})
	if err != nil || res.Chroot || strings.Contains(h.files[sftpConf], "ChrootDirectory") {
		t.Fatalf("varsayılan kilitsiz olmalı: %v %+v", err, res)
	}
	res, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"})
	if err != nil || !res.Chroot || !strings.Contains(h.files[sftpConf], "ChrootDirectory /srv/sites") ||
		!strings.Contains(h.files[sftpConf], "-d /ornek.com") {
		t.Fatalf("%v %+v\n%s", err, res, h.files[sftpConf])
	}
	if _, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"}); err == nil {
		t.Fatal("ikinci açma reddedilmeli")
	}
	// the flag survives a password reset and shows in the status
	if _, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "reset_password"}); err != nil {
		t.Fatal(err)
	}
	if res, _ = l.SFTP("ornek.com", sites.SFTPOp{Op: "status"}); !res.Chroot {
		t.Fatalf("parola yenilenince bayrak kayboldu: %+v", res)
	}
	res, err = l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_off"})
	if err != nil || res.Chroot || strings.Contains(h.files[sftpConf], "ChrootDirectory") {
		t.Fatalf("%v %+v", err, res)
	}
}

// sshd -t cannot see a bad chroot owner or mode (it fails at login), so the agent checks the path itself.
func TestSFTPChrootRefusesUnsafePath(t *testing.T) {
	for name, out := range map[string]string{
		"sahip root değil":     "0 755 /\n0 755 /srv\n1000 755 /srv/sites",
		"grup yazabilir":       "0 755 /\n0 775 /srv\n0 755 /srv/sites",
		"herkes yazabilir":     "0 755 /\n0 755 /srv\n0 777 /srv/sites",
		"eksik çıktı":          "0 755 /srv/sites",
		"geçersiz izin değeri": "0 755 /\n0 755 /srv\n0 zzz /srv/sites",
	} {
		l, h := newSFTP()
		h.statOut = out
		if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err != nil {
			t.Fatal(err)
		}
		if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"}); err == nil {
			t.Errorf("%s: kilitleme açıldı", name)
		}
		if strings.Contains(h.files[sftpConf], "ChrootDirectory") {
			t.Errorf("%s: sshd ayarına yazıldı", name)
		}
	}
}

// A rejected sshd config must roll the marker back too, or the next apply would write the rejected setting again.
func TestSFTPChrootRollsBackWhenSSHDRejects(t *testing.T) {
	l, h := newSFTP()
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err != nil {
		t.Fatal(err)
	}
	h.sshdFails = true
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	h.sshdFails = false
	if l.sftpChrootOn(context.Background(), "ornek.com") || strings.Contains(h.files[sftpConf], "ChrootDirectory") {
		t.Fatalf("geri alınmadı: %q", h.files[sftpState+"/ornek.com"])
	}
}

// The periodic sweep must carry the flag: a drop-in rebuilt from the markers keeps the confined sites confined.
func TestSFTPReconcileKeepsChroot(t *testing.T) {
	l, h := newSFTP()
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "enable"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SFTP("ornek.com", sites.SFTPOp{Op: "chroot_on"}); err != nil {
		t.Fatal(err)
	}
	h.files[sftpConf] = "# old\n"
	l.sftpReconcile(context.Background())
	if !strings.Contains(h.files[sftpConf], "ChrootDirectory /srv/sites") {
		t.Fatalf("bayrak uzlaştırmada kayboldu:\n%s", h.files[sftpConf])
	}
}

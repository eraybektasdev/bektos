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

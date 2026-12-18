package agent

import (
	"os"
	"testing"
)

func TestRPMNameFromNEVRA(t *testing.T) {
	for in, want := range map[string]string{
		"NetworkManager-1:1.58.0-4.el10_3.x86_64": "NetworkManager",
		"c-ares-1.34.6-5.el10_3.2.x86_64":         "c-ares",
		"dbus-common-1:1.14.10-6.el10_3.1.noarch": "dbus-common",
		"kernel-6.12.0-55.el10.x86_64":            "kernel",
		"bozuk":                                   "",
	} {
		if got := rpmNameFromNEVRA(in); got != want {
			t.Errorf("rpmNameFromNEVRA(%q)=%q, beklenen %q", in, got, want)
		}
	}
}

func TestDnfUpdatesMarkSecurity(t *testing.T) {
	secOut := "ALSA-2026:98586  Important/Sec. NetworkManager-1:1.58.0-4.el10_3.x86_64\n" +
		"ALSA-2026:1  Moderate/Sec. c-ares-1.34.6-5.el10_3.2.x86_64\n" +
		"ALBA-2026:2  bugfix  vim-9.1-1.el10.x86_64\n" // hata düzeltmesi: güvenlik değil
	up := parseNameArchEVR("NetworkManager x86_64 1:1.58.0-4.el10_3\nc-ares x86_64 1.34.6-5.el10_3.2\nvim x86_64 9.1-1.el10\n")
	inst := parseNameArchEVR("NetworkManager x86_64 1:1.57.0-1.el10\nvim x86_64 9.0-1.el10\n")
	got := buildDnfUpdates(up, inst, parseDnfSecurity(secOut))
	if len(got) != 3 || !got[0].Security || !got[1].Security || got[2].Security || got[2].Name != "vim" {
		t.Fatalf("güvenlik güncellemeleri öne alınmalı: %+v", got)
	}
	if got[0].Name != "NetworkManager" || got[0].From != "1:1.57.0-1.el10" || got[0].To != "1:1.58.0-4.el10_3" {
		t.Fatalf("sürümler: %+v", got[0])
	}
}

func TestDetectRHELFamily(t *testing.T) {
	dir := t.TempDir()
	w := func(name, body string) string {
		p := dir + "/" + name
		if err := osWriteFile(p, body); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := map[string]bool{
		"ID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"\n": true,
		"ID=rocky\nID_LIKE=\"rhel centos fedora\"\n":         true,
		"ID=ubuntu\nID_LIKE=debian\n":                        false,
		"ID=debian\n":                                        false,
	}
	i := 0
	for body, want := range cases {
		i++
		if got := detectRHELFamily(w("os"+string(rune('a'+i)), body)); got != want {
			t.Errorf("detectRHELFamily(%q)=%v, beklenen %v", body, got, want)
		}
	}
	if detectRHELFamily(dir + "/yok") {
		t.Error("dosya yokken false olmalı")
	}
}

func osWriteFile(p, body string) error { return os.WriteFile(p, []byte(body), 0o644) }

package agent

import (
	"context"
	"strings"
	"testing"
)

type usageHost struct{ *fakeHost }

func (u *usageHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	u.fakeHost.cmds = append(u.fakeHost.cmds, c)
	switch {
	case name == "ls":
		return "ornek.com\nlost+found\n../x\nbaska.org\n", nil
	case name == "du" && strings.HasSuffix(c, "/srv/sites/ornek.com"):
		return "2048\t/srv/sites/ornek.com\n", nil
	case name == "du" && strings.Contains(c, "/var/backups/bektos/ornek.com"):
		return "512\t/var/backups/bektos/ornek.com\n", nil
	case name == "du":
		return "", errString("yok") // no backups yet
	case name == "ps" && strings.Contains(c, ident("ornek.com")):
		return "  1000  1.5\n  2000  0.5\n", nil
	case name == "ps":
		return "", errString("exit 1") // no processes
	}
	return "", nil
}

func TestUsage(t *testing.T) {
	l := &Linux{H: &usageHost{newFake()}}
	got, err := l.Usage()
	if err != nil || len(got) != 2 {
		t.Fatalf("yalnızca geçerli alan adları: %+v %v", got, err)
	}
	u := got[0]
	if u.Domain != "ornek.com" || u.DiskKB != 2048 || u.BackupKB != 512 || u.RSSKB != 3000 || u.CPU != 2.0 || u.Procs != 2 {
		t.Fatalf("%+v", u)
	}
	if got[1].Domain != "baska.org" || got[1].DiskKB != 0 || got[1].Procs != 0 {
		t.Fatalf("%+v", got[1])
	}
}

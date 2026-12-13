package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// cronHost serves `cat` from the files the agent wrote, like a real disk would.
type cronHost struct{ *bkHost }

func (c *cronHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "cat" {
		c.bkHost.rec("cat " + strings.Join(args, " "))
		if v, ok := c.fakeHost.files[args[len(args)-1]]; ok {
			return v, nil
		}
		return "", errNo
	}
	if name == "runuser" && len(args) > 3 && args[3] == "stat" { // the log size is read as the site user
		c.bkHost.rec(name + " " + strings.Join(args, " "))
		return c.bkHost.statOut, nil
	}
	return c.bkHost.Run(ctx, stdin, name, args...)
}

func newCron(wp bool) (*Linux, *cronHost) {
	h := &cronHost{&bkHost{fakeHost: newFake(), wp: wp, app: !wp}}
	h.bkHost.statOut = "10"
	return &Linux{H: h}, h
}

func TestCronAddWritesFileAsSiteUser(t *testing.T) {
	l, h := newCron(true)
	res, err := l.Cron("ornek.com", sites.CronOp{Op: "add", Job: &sites.CronJob{Schedule: "*/15  *  * * *", Command: "php cleanup.php --pct=50%", Label: "temizlik"}})
	if err != nil || len(res.Jobs) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	f := h.files["/etc/cron.d/bektos-"+ident("ornek.com")]
	if !strings.Contains(f, "*/15 * * * * "+ident("ornek.com")+" cd /srv/sites/ornek.com/public && ( php cleanup.php --pct=50\\% ) >> /srv/sites/ornek.com/cron.log 2>&1") {
		t.Fatalf("cron dosyası: %q", f)
	}
	if h.modes["/etc/cron.d/bektos-"+ident("ornek.com")] != 0o644 || h.modes["/var/lib/bektos/cron/ornek.com.json"] != 0o600 {
		t.Fatal("dosya izinleri yanlış")
	}
	// second call reads state back
	res, _ = l.Cron("ornek.com", sites.CronOp{Op: "list"})
	if len(res.Jobs) != 1 || res.Jobs[0].Label != "temizlik" {
		t.Fatalf("%+v", res)
	}
}

func TestCronRejectsBadInput(t *testing.T) {
	l, h := newCron(true)
	for _, j := range []sites.CronJob{
		{Schedule: "* * * *", Command: "x"},
		{Schedule: "61 * * * *", Command: "x"},
		{Schedule: "* * * * mon", Command: "x"},
		{Schedule: "*/0 * * * *", Command: "x"},
		{Schedule: "5-1 * * * *", Command: "x"},
		{Schedule: "* * * * *", Command: "x\n* * * * * root evil"},
		{Schedule: "* * * * *", Command: ""},
		{Schedule: "* * * * *", Command: strings.Repeat("a", 501)},
		{Schedule: "* * * * *", Command: "x", Label: "a\nb"},
	} {
		if _, err := l.Cron("ornek.com", sites.CronOp{Op: "add", Job: &j}); err == nil {
			t.Errorf("kabul edildi: %+v", j)
		}
	}
	if len(h.files) != 0 {
		t.Fatal("geçersiz girdi dosya yazdırdı")
	}
	if _, err := l.Cron("../etc", sites.CronOp{Op: "list"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
}

func TestCronLimitDeleteAndLast(t *testing.T) {
	l, h := newCron(false)
	for i := 0; i < sites.MaxCronJobs; i++ {
		if _, err := l.Cron("ornek.com", sites.CronOp{Op: "add", Job: &sites.CronJob{Schedule: "@daily", Command: "node job.js"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Cron("ornek.com", sites.CronOp{Op: "add", Job: &sites.CronJob{Schedule: "@daily", Command: "x"}}); err == nil {
		t.Fatal("sınır aşıldı")
	}
	res, _ := l.Cron("ornek.com", sites.CronOp{Op: "list"})
	if !strings.Contains(h.files["/etc/cron.d/bektos-"+ident("ornek.com")], "cd /srv/sites/ornek.com && ") {
		t.Fatal("uygulama sitesi ana klasörde çalışmalı")
	}
	for _, j := range res.Jobs {
		if _, err := l.Cron("ornek.com", sites.CronOp{Op: "delete", ID: j.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.removed) == 0 || h.removed[len(h.removed)-1] != "/etc/cron.d/bektos-"+ident("ornek.com") {
		t.Fatalf("son görev silinince cron dosyası kalkmalı: %v", h.removed)
	}
	if _, err := l.Cron("ornek.com", sites.CronOp{Op: "delete", ID: "zzzzzzzz"}); err == nil {
		t.Fatal("olmayan görev")
	}
}

func TestWPCronSwitch(t *testing.T) {
	l, h := newCron(true)
	res, err := l.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: true})
	if err != nil || !res.WPCron {
		t.Fatalf("%v %+v", err, res)
	}
	if !strings.Contains(h.files["/etc/cron.d/bektos-"+ident("ornek.com")], "wp cron event run --due-now --path=/srv/sites/ornek.com/public") {
		t.Fatal("wp-cron işi yazılmadı")
	}
	if i, j := idx(h.fakeHost, "config set DISABLE_WP_CRON true --raw --anchor=require_once ABSPATH"), idx(h.fakeHost, "runuser -u "+ident("ornek.com")); i < 0 || j < 0 {
		t.Fatalf("wp-config ayarı site kullanıcısıyla yapılmalı: %v", h.cmds)
	}
	if _, err := l.Cron("ornek.com", sites.CronOp{Op: "delete", ID: "wpcron"}); err == nil {
		t.Fatal("wpcron işi normal silmeyle kalkmamalı")
	}
	res, err = l.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: false})
	if err != nil || res.WPCron || len(res.Jobs) != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if idx(h.fakeHost, "config set DISABLE_WP_CRON false --raw --anchor=require_once ABSPATH") < 0 {
		t.Fatal("WordPress tetiklemesi geri verilmeli")
	}
	// failure to restore the trigger must keep the job (nothing would run otherwise)
	// switching on that fails leaves nothing behind
	h.failOn = "DISABLE_WP_CRON true"
	l3, h3 := newCron(true)
	h3.failOn = "DISABLE_WP_CRON true"
	if _, err := l3.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: true}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if r, _ := l3.Cron("ornek.com", sites.CronOp{Op: "list"}); r.WPCron || len(r.Jobs) != 0 {
		t.Fatalf("başarısız açma geri alınmalı: %+v", r)
	}
	h.failOn = ""
	l.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: true})
	h.failOn = "DISABLE_WP_CRON false"
	if _, err := l.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: false}); err == nil {
		t.Fatal("hata beklenirdi")
	}
	h.failOn = ""
	if res, _ := l.Cron("ornek.com", sites.CronOp{Op: "list"}); !res.WPCron {
		t.Fatal("hata sonrası iş silinmemeli")
	}
	l2, _ := newCron(false)
	if _, err := l2.Cron("ornek.com", sites.CronOp{Op: "wpcron", Enabled: true}); err == nil {
		t.Fatal("WordPress dışında olmaz")
	}
}

func TestCronLogTrim(t *testing.T) {
	l, h := newCron(true)
	h.statOut = "2000000"
	l.Cron("ornek.com", sites.CronOp{Op: "list"})
	u := ident("ornek.com")
	if idx(h.fakeHost, "runuser -u "+u+" -- truncate -s 0 -- /srv/sites/ornek.com/cron.log") < 0 {
		t.Fatalf("büyük günlük site kullanıcısıyla kısaltılmalı: %v", h.cmds)
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "truncate ") || strings.HasPrefix(c, "stat ") || strings.HasPrefix(c, "tail ") {
			t.Fatalf("log işlemi root olarak yapılmamalı: %q", c)
		}
	}
}

// cron.log sits in a directory the site user controls: reading it as root would follow a planted symlink.
func TestCronLogReadAsSiteUser(t *testing.T) {
	l, h := newCron(true)
	if _, err := l.Cron("ornek.com", sites.CronOp{Op: "log"}); err != nil {
		t.Fatal(err)
	}
	if idx(h.fakeHost, "runuser -u "+ident("ornek.com")+" -- tail -c 20000 -- /srv/sites/ornek.com/cron.log") < 0 {
		t.Fatalf("log site kullanıcısıyla okunmalı: %v", h.cmds)
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "tail ") {
			t.Fatalf("root tail: %q", c)
		}
	}
}

func TestScheduleValidatorAccepts(t *testing.T) {
	for _, s := range []string{"* * * * *", "0 3 * * *", "*/5 * * * *", "0 0 1,15 * *", "30 2 * * 1-5", "@weekly", "0 9-17/2 * * 0"} {
		if _, err := sites.ValidateSchedule(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

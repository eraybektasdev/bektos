package agent

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maintRefreshEvery is how often a held maintenance mode rewrites its .maintenance file. WordPress ignores the file
// once it is 10 minutes old, and its own plugin/theme/core upgrader deletes it when one upgrade ends, so a long operation
// (a big backup, "update all") would otherwise lose the protection halfway. A variable so tests can shorten it.
var maintRefreshEvery = 30 * time.Second

// holdMaintenance puts a WordPress site into WordPress's own maintenance mode (wp maintenance-mode, the .maintenance file:
// visitors get 503, nothing reaches the database) for the length of an operation that can end by restoring the backup it
// took first. Without it everything written between the backup and the restore (orders, comments, uploads) is gone after
// an automatic rollback, and a rename deletes the old site together with what was written after its backup.
//
// Call it BEFORE the backup, so the dump and the files are one consistent state. It returns the function that turns the
// mode off again and whether this call switched the mode on; release is safe to call more than once. A site that is already in maintenance mode is left as it is
// (release does nothing), and when the mode cannot be switched on the operation goes ahead with a warning step.
//
// While the mode is held a goroutine rewrites the .maintenance file every maintRefreshEvery (its timestamp is what
// WordPress compares with the 10-minute limit); release stops it before the mode is switched off. This is a window
// reducer, not a lock: between a deletion by WordPress's own upgrader and the next rewrite the site answers normally.
//
// The backup that follows is taken in maintenance mode, so a restore from it brings the .maintenance file back: a caller
// that releases early (wpReplace) must call maintOff again after restoring.
func (l *Linux) holdMaintenance(ctx context.Context, domain string, add func(string)) (release func(), held bool) {
	id := ident(domain)
	wp := func(c context.Context, act string) (string, error) {
		return l.H.Run(c, "", "runuser", "-u", id, "--", "wp", "--path="+sitesRoot+"/"+domain+"/public",
			"--skip-plugins", "--skip-themes", "maintenance-mode", act)
	}
	if out, e := wp(ctx, "status"); e == nil && strings.Contains(strings.ToLower(out), "is active") {
		add("site zaten bakım modunda; olduğu gibi bırakılacak")
		return func() {}, false
	}
	if _, e := wp(ctx, "activate"); e != nil {
		add("UYARI: bakım modu açılamadı (" + shortErr(e) + "); işlem sürerken gelen yazmalar (sipariş, yorum, yükleme) geri alma olursa kaybolabilir")
		return func() {}, false
	}
	add("bakım modu açıldı (işlem bitene kadar ziyaretçiler 503 görür, veritabanına yazma olmaz)")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	every := maintRefreshEvery
	go func() {
		defer wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				l.maintRefresh(ctx, domain)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			wg.Wait() // no rewrite may land after the switch-off
			l.maintOff(ctx, domain)
		})
	}, true
}

// maintRefresh rewrites the .maintenance file with the current time, exactly as wp-cli writes it, as the site user.
// A failure (the site is being swapped by a restore at that moment) is ignored: the next round tries again.
func (l *Linux) maintRefresh(ctx context.Context, domain string) {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, _ = l.H.Run(rctx, "<?php $upgrading = "+strconv.FormatInt(time.Now().Unix(), 10)+"; ?>", "runuser", "-u", ident(domain), "--",
		"sh", "-c", `cat > "$1"`, "_", sitesRoot+"/"+domain+"/public/.maintenance")
}

// maintOff switches WordPress's maintenance mode off. It runs on a fresh context (the one in use may be the reason the
// operation ended) and does not stop at wp-cli failing: wp-cli needs a loadable WordPress, a restore may just have
// replaced it, and "already deactivated" is an error too. So when wp-cli does not do it the file is removed as the site
// user (never as root: the site user controls the path).
func (l *Linux) maintOff(ctx context.Context, domain string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	id := ident(domain)
	public := sitesRoot + "/" + domain + "/public"
	if _, e := l.H.Run(rctx, "", "runuser", "-u", id, "--", "wp", "--path="+public,
		"--skip-plugins", "--skip-themes", "maintenance-mode", "deactivate"); e != nil {
		_, _ = l.H.Run(rctx, "", "runuser", "-u", id, "--", "rm", "-f", "--", public+"/.maintenance")
	}
}

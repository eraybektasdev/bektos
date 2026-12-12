package agent

import (
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// Operations that can end in restoring their own safety backup (guarded updates, search-replace, push, rename) must stop
// the site from taking writes from before the backup, else the restore (or the removal of the old site) erases them.

const mtCmd = "maintenance-mode "

func lastIdx(h *fakeHost, sub string) int {
	n := -1
	for i, c := range h.cmds {
		if strings.Contains(c, sub) {
			n = i
		}
	}
	return n
}

func TestWPUpdateHoldsMaintenanceFromBeforeBackupToAfterRestore(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "bektos-ok", err: true})
	if _, err := l.WPUpdate("ornek.com", "plugin", ""); err == nil {
		t.Fatal("geri alma hatası bekleniyordu")
	}
	on, dump, restore, off := idx(h.fakeHost, mtCmd+"activate"), idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, "tar --acls --no-same-owner -xzf"), lastIdx(h.fakeHost, mtCmd+"deactivate")
	if on < 0 || dump < on || restore < dump || off < restore {
		t.Fatalf("bakım modu yedekten ÖNCE açılmalı, geri yüklemeden SONRA kapanmalı: on=%d dump=%d restore=%d off=%d\n%v", on, dump, restore, off, h.cmds)
	}
	if !strings.Contains(h.cmds[on], "runuser -u "+ident("ornek.com")+" -- wp --path=/srv/sites/ornek.com/public") {
		t.Fatalf("bakım modu site kullanıcısıyla açılmalı: %s", h.cmds[on])
	}
}

func TestWPUpdateSuccessReleasesMaintenance(t *testing.T) {
	l, h := newWPK()
	res, err := l.WPUpdate("ornek.com", "all", "")
	if err != nil {
		t.Fatal(err)
	}
	on, chk, off := idx(h.fakeHost, mtCmd+"activate"), idx(h.fakeHost, "bektos-ok"), lastIdx(h.fakeHost, mtCmd+"deactivate")
	if on < 0 || chk < on || off < chk {
		t.Fatalf("on=%d chk=%d off=%d: %v", on, chk, off, h.cmds)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "bakım modu açıldı") {
		t.Fatalf("adımlar: %v", res.Steps)
	}
}

func TestWPUpdateFailedBackupReleasesMaintenance(t *testing.T) {
	l, h := newWPK()
	h.failOn = "mysqldump"
	if _, err := l.WPUpdate("ornek.com", "core", ""); err == nil || h.has("core update") {
		t.Fatalf("yedeksiz güncelleme yapılmamalı: %v", err)
	}
	if h.count(mtCmd+"activate") != 1 || h.count(mtCmd+"deactivate") != 1 {
		t.Fatalf("site bakımda bırakılmamalı: %v", h.cmds)
	}
}

func TestMaintenanceAlreadyActiveIsLeftAlone(t *testing.T) {
	l, h := newWPK(wpkRule{sub: mtCmd + "status", out: "Maintenance mode is active."})
	if _, err := l.WPUpdate("ornek.com", "core", ""); err != nil {
		t.Fatal(err)
	}
	if h.has(mtCmd+"activate") || h.has(mtCmd+"deactivate") {
		t.Fatalf("zaten bakımdaki siteye dokunulmamalı: %v", h.cmds)
	}
}

func TestMaintenanceActivationFailureWarnsAndContinues(t *testing.T) {
	l, h := newWPK(wpkRule{sub: mtCmd + "activate", err: true})
	res, err := l.WPUpdate("ornek.com", "core", "")
	if err != nil || !h.has("core update") {
		t.Fatalf("güncelleme yine de çalışmalı: %v", err)
	}
	if !strings.Contains(strings.Join(res.Steps, "|"), "UYARI: bakım modu açılamadı") || h.has(mtCmd+"deactivate") {
		t.Fatalf("uyarı adımı: %v", res.Steps)
	}
}

func TestWPKitReplaceHoldsMaintenanceUntilHTTPCheck(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}}); err != nil {
		t.Fatal(err)
	}
	first, on, dump, off := idx(h.fakeHost, "http_code"), idx(h.fakeHost, mtCmd+"activate"), idx(h.fakeHost, "mysqldump"), idx(h.fakeHost, mtCmd+"deactivate")
	last := lastIdx(h.fakeHost, "http_code")
	// the "before" HTTP probe runs while the site still answers normally; the "after" probe only once maintenance is off
	if !(first >= 0 && first < on && on < dump && dump < off && off < last) {
		t.Fatalf("sıra yanlış ilk-http=%d aç=%d yedek=%d kapat=%d son-http=%d\n%v", first, on, dump, off, last, h.cmds)
	}
}

func TestWPKitReplaceRollbackStaysInMaintenanceUntilRestored(t *testing.T) {
	l, h := newWPK(wpkRule{sub: "search-replace", out: replTable}, wpkRule{sub: "--no-color eval", err: true})
	if _, err := l.WPKit("ornek.com", sites.WPKitOp{Op: "replace", Pairs: []sites.WPReplacePair{{Search: "https://canli.com", Replace: "https://t.com"}}}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	restore, off := idx(h.fakeHost, "tar --acls --no-same-owner -xzf"), lastIdx(h.fakeHost, mtCmd+"deactivate")
	if restore < 0 || off < restore {
		t.Fatalf("bakım modu geri yüklemeden sonra kapanmalı: restore=%d off=%d %v", restore, off, h.cmds)
	}
}

func TestPushHoldsMaintenanceOnLiveSite(t *testing.T) {
	h := newPush()
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "all"); err != nil {
		t.Fatal(err)
	}
	live := "runuser -u " + ident("dst.com") + " -- wp --path=/srv/sites/dst.com/public --skip-plugins --skip-themes " + mtCmd
	on, dump, chk, off := idx(h.fakeHost, live+"activate"), idx(h.fakeHost, "mysqldump --single-transaction --quick --result-file=/var/backups/bektos/dst.com/"), idx(h.fakeHost, "eval echo 'bektos-ok';"), lastIdx(h.fakeHost, live+"deactivate")
	if on < 0 || dump < on || chk < dump || off < chk {
		t.Fatalf("canlı site bakıma alınmalı: aç=%d yedek=%d denetim=%d kapat=%d\n%v", on, dump, chk, off, h.cmds)
	}
	if h.has("--path=/srv/sites/src.com/public --skip-plugins --skip-themes " + mtCmd) {
		t.Fatal("staging sitesi bakıma alınmamalı")
	}
}

func TestPushRollbackReleasesMaintenanceAfterRestore(t *testing.T) {
	h := newPush()
	h.failOn = "search-replace"
	h.bkHost.archives = "20200101000000.tar.gz"
	h.bkHost.listing = "db.sql\npublic/wp-config.php"
	if _, err := (&Linux{H: h}).Push("src.com", "dst.com", "all"); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	restore, off := idx(h.fakeHost, "tar --acls --no-same-owner -xzf"), lastIdx(h.fakeHost, mtCmd+"deactivate")
	if restore < 0 || off < restore {
		t.Fatalf("restore=%d off=%d %v", restore, off, h.cmds)
	}
}

func (h *mvHost) lastAt(sub string) int {
	n := -1
	for i, c := range h.cmds {
		if strings.Contains(c, sub) {
			n = i
		}
	}
	return n
}

func TestMoveRenameWordPressHoldsOldSiteAndReleasesTheCopy(t *testing.T) {
	h := newMV("wordpress")
	if _, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew}); err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	oldU := "runuser -u " + ident(mvOld) + " -- wp --path=" + sitesRoot + "/" + mvOld + "/public --skip-plugins --skip-themes " + mtCmd
	newU := "runuser -u " + ident(mvNew) + " -- wp --path=" + sitesRoot + "/" + mvNew + "/public --skip-plugins --skip-themes " + mtCmd
	on, backup, verify, offNew, del := h.at(oldU+"activate"), h.at("tar --acls -czf"), h.at("core is-installed"), h.at(newU+"deactivate"), h.at("userdel --remove "+ident(mvOld))
	if !(on >= 0 && on < backup && backup < verify && verify < offNew && offNew < del) {
		t.Fatalf("eski site yedekten önce bakıma alınmalı, kopya doğrulanınca bakımdan çıkmalı: aç=%d yedek=%d doğrula=%d yeni-kapat=%d sil=%d\n%v", on, backup, verify, offNew, del, h.cmds)
	}
}

func TestMoveRenameFailureBringsOldSiteBackFromMaintenance(t *testing.T) {
	h := newMV("wordpress")
	h.failOn = "core is-installed"
	if _, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew}); err == nil {
		t.Fatal("hata bekleniyordu")
	}
	oldU := "runuser -u " + ident(mvOld) + " -- wp --path=" + sitesRoot + "/" + mvOld + "/public --skip-plugins --skip-themes " + mtCmd
	on, off := h.at(oldU+"activate"), h.lastAt(oldU+"deactivate")
	if on < 0 || off < on {
		t.Fatalf("başarısız taşımada eski site bakımda kalmamalı: %v", h.cmds)
	}
}

func TestMoveRenameStaticHasNoMaintenanceButWarns(t *testing.T) {
	h := newMV("static")
	if _, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew}); err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	if h.has(mtCmd) {
		t.Fatalf("statik sitede wp çalıştırılmamalı: %v", h.cmds)
	}
	res, err := mv(newMV("static"), mvOld, sites.MoveOp{Op: "preflight", To: mvNew})
	if err != nil || !strings.Contains(strings.Join(res.Warnings, "|"), "bakım modu yok") {
		t.Fatalf("önizleme uyarısı: %v %v", res.Warnings, err)
	}
	res, err = mv(newMV("wordpress"), mvOld, sites.MoveOp{Op: "preflight", To: mvNew})
	if err != nil || !strings.Contains(strings.Join(res.Warnings, "|"), "bakım modunda") {
		t.Fatalf("WordPress önizleme uyarısı: %v %v", res.Warnings, err)
	}
}

// When wp-cli cannot switch the copy's maintenance mode off, the file itself is removed (as the new site's user), so the
// new site does not start out in a mode its owner cannot see how to leave.
func TestMoveRenameNewSiteMaintenanceFallsBackToRemovingTheFile(t *testing.T) {
	h := newMV("wordpress")
	h.failOn = "maintenance-mode deactivate"
	if _, err := mv(h, mvOld, sites.MoveOp{Op: "rename", To: mvNew}); err != nil {
		t.Fatalf("%v\n%v", err, h.cmds)
	}
	want := "runuser -u " + ident(mvNew) + " -- rm -f -- " + sitesRoot + "/" + mvNew + "/public/.maintenance"
	if !h.has(want) {
		t.Fatalf("yedek silme komutu yok (%s): %v", want, h.cmds)
	}
}

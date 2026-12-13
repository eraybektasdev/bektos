package sites

import (
	"strings"
	"testing"
)

func TestCatalogIsConsistent(t *testing.T) {
	if err := CheckCatalog(); err != nil {
		t.Fatal(err)
	}
	list := Catalog()
	if len(list) < 4 || len(list) > 6 {
		t.Fatalf("katalog 4-6 giriş olmalı: %d", len(list))
	}
	ids := map[string]bool{}
	var php, static int
	for _, e := range list {
		ids[e.ID] = true
		if e.SiteKind == "php" {
			php++
		} else {
			static++
		}
		if e.Source.Type == SrcArchive && !strings.HasPrefix(e.Source.URL, "https://") {
			t.Errorf("%s: https değil", e.ID)
		}
		if e.Source.Type == SrcArchive && strings.Contains(e.Source.URL, e.Version) == false {
			t.Errorf("%s: arşiv adresi sürümü içermeli (sabitlenmiş): %s", e.ID, e.Source.URL)
		}
	}
	for _, want := range []string{"nextcloud", "matomo", "laravel"} {
		if !ids[want] {
			t.Errorf("%s yok", want)
		}
	}
	if php < 3 || static < 1 {
		t.Errorf("php=%d static=%d", php, static)
	}
	if e, ok := CatalogByID("nextcloud"); !ok || e.Source.SHA256 == "" {
		t.Error("nextcloud")
	}
	if _, ok := CatalogByID("wordpress"); ok {
		t.Error("WordPress katalogda değil (kurulum sihirbazı var)")
	}
	// Catalog() kopya döndürür: dışarıdan değiştirmek kataloğu bozmamalı
	list[0].Source.URL = "https://evil.example/x.zip"
	if e, _ := CatalogByID(list[0].ID); strings.Contains(e.Source.URL, "evil") {
		t.Error("katalog dışarıdan değiştirilebildi")
	}
}

func TestCheckCatalogRejectsUnpinned(t *testing.T) {
	orig := catalog
	defer func() { catalog = orig }()
	good := orig[0]
	mut := func(f func(e *CatalogEntry)) error {
		e := good
		f(&e)
		catalog = []CatalogEntry{e}
		return CheckCatalog()
	}
	for name, f := range map[string]func(e *CatalogEntry){
		"latest": func(e *CatalogEntry) { e.Source.URL = "https://download.nextcloud.com/server/releases/latest.zip" },
		"http": func(e *CatalogEntry) {
			e.Source.URL = "http://download.nextcloud.com/server/releases/nextcloud-35.0.3.zip"
		},
		"sha-yok":   func(e *CatalogEntry) { e.Source.SHA256 = "" },
		"sha-büyük": func(e *CatalogEntry) { e.Source.SHA256 = strings.ToUpper(e.Source.SHA256) },
		"sha-kısa":  func(e *CatalogEntry) { e.Source.SHA256 = e.Source.SHA256[:40] },
		"tar": func(e *CatalogEntry) {
			e.Source.URL = "https://download.nextcloud.com/server/releases/nextcloud-35.0.3.tar.bz2"
		},
		"sorgu": func(e *CatalogEntry) { e.Source.URL += "?x=1" },
		"tür":   func(e *CatalogEntry) { e.Source.Type = "git" },
		"id":    func(e *CatalogEntry) { e.ID = "../x" },
	} {
		if err := mut(f); err == nil {
			t.Errorf("%s: kabul edildi", name)
		}
	}
	if err := mut(func(e *CatalogEntry) {}); err != nil {
		t.Fatal(err)
	}
	catalog = []CatalogEntry{good, good}
	if CheckCatalog() == nil {
		t.Error("yinelenen kimlik kabul edildi")
	}
	lv, _ := CatalogByID("laravel")
	lv.Source.Version = "^13.0" // aralık değil, tam sürüm
	catalog = []CatalogEntry{lv}
	if CheckCatalog() == nil {
		t.Error("composer aralığı kabul edildi")
	}
}

func TestValidateCatalogInput(t *testing.T) {
	nc, _ := CatalogByID("nextcloud")
	sc, _ := CatalogByID("static-landing")
	in, err := ValidateCatalogInput(nc, CatalogInput{Domain: " Bulut.Ornek.COM ", Title: "Bulut 1", PHPVersion: "8.4", AdminUser: "yonetici"})
	if err != nil || in.Domain != "bulut.ornek.com" {
		t.Fatalf("%v %+v", err, in)
	}
	for _, bad := range []CatalogInput{
		{Domain: "x"}, {Domain: "a b.com"}, {Domain: "a.com", Title: "<b>"}, {Domain: "a.com", Title: strings.Repeat("a", 61)}, {Domain: "a.com", Title: `a"b`},
		{Domain: "a.com", PHPVersion: "8.2"}, {Domain: "a.com", PHPVersion: "8.3 "}, {Domain: "a.com", PHPVersion: "abc"}, {Domain: "a.com", AdminUser: "a b"}, {Domain: "a.com", AdminUser: "ab"},
		{Domain: "a.com", AdminUser: "-ab"},
	} {
		if _, err := ValidateCatalogInput(nc, bad); err == nil {
			t.Errorf("%+v kabul edildi", bad)
		}
	}
	if _, err := ValidateCatalogInput(sc, CatalogInput{Domain: "a.com", PHPVersion: "8.3"}); err == nil {
		t.Error("statik şablonda PHP sürümü seçilemez")
	}
	if _, err := ValidateCatalogInput(sc, CatalogInput{Domain: "a.com", AdminUser: "abc"}); err == nil {
		t.Error("statik şablonda yönetici adı yok")
	}
	mt, _ := CatalogByID("matomo")
	if _, err := ValidateCatalogInput(mt, CatalogInput{Domain: "a.com", AdminUser: "abc"}); err == nil {
		t.Error("Matomo yönetici adını kendi sihirbazında alır")
	}
	if _, err := ValidateCatalogInput(mt, CatalogInput{Domain: "a.com", PHPVersion: "8.10"}); err != nil {
		t.Errorf("8.10 >= 8.1: %v", err)
	}
}

func TestPHPLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"8.2", "8.3", true}, {"8.3", "8.3", false}, {"8.10", "8.3", false}, {"8.3", "8.10", true}, {"7.4", "8.1", true}, {"9.0", "8.5", false}} {
		if phpLess(c.a, c.b) != c.want {
			t.Errorf("%s < %s", c.a, c.b)
		}
	}
}

func TestCatalogFit(t *testing.T) {
	nc, _ := CatalogByID("nextcloud")
	full := append([]string{}, nc.Requires.PHPExt...)
	env := CatalogEnv{PHPDefault: "8.3", Composer: true, Unzip: true, DiskFreeMB: 50000, Modules: map[string][]string{"8.2": full, "8.3": full, "8.4": full[1:]}}
	f := nc.Fit(env, true)
	if len(f.Blockers) != 0 || len(f.PHP) != 1 || f.PHP[0] != "8.3" || f.Default != "8.3" {
		t.Fatalf("8.2 çok eski, 8.4 eklenti eksik: %+v", f)
	}
	env.Modules["8.4"] = full
	if f = nc.Fit(env, true); len(f.PHP) != 2 || f.PHP[0] != "8.4" || f.Default != "8.3" {
		t.Fatalf("varsayılan php uygunsa o seçilir, liste en yeni önce: %+v", f)
	}
	env.PHPDefault = "8.2"
	if f = nc.Fit(env, true); f.Default != "8.4" {
		t.Fatalf("varsayılan uygun değilse en yeni uygun: %+v", f)
	}
	env.Modules = map[string][]string{"8.2": full}
	f = nc.Fit(env, true)
	if len(f.Blockers) != 1 || !strings.Contains(f.Blockers[0], "PHP 8.3") || len(f.PHP) != 0 {
		t.Fatalf("%+v", f)
	}
	env.Modules = map[string][]string{"8.3": full[1:]}
	if f = nc.Fit(env, true); len(f.Blockers) != 1 || !strings.Contains(f.Blockers[0], full[0]) {
		t.Fatalf("eksik eklenti adı söylenmeli: %+v", f)
	}
	lv, _ := CatalogByID("laravel")
	env = CatalogEnv{Modules: map[string][]string{"8.3": lv.Requires.PHPExt}, Composer: false, Unzip: false, DiskFreeMB: 10}
	if f = lv.Fit(env, true); len(f.Blockers) != 3 {
		t.Fatalf("composer, unzip, disk: %+v", f)
	}
	st, _ := CatalogByID("static-soon")
	if f = st.Fit(CatalogEnv{}, true); len(f.Blockers) != 0 {
		t.Fatalf("statik şablonun gereksinimi yok: %+v", f)
	}
	if f = nc.Fit(CatalogEnv{}, false); len(f.Blockers) != 0 {
		t.Fatal("sunucu bilinmiyorsa engel üretilmez")
	}
}

func TestCatalogPlan(t *testing.T) {
	for _, e := range Catalog() {
		p := CatalogPlan(e)
		if len(p) < 3 {
			t.Errorf("%s: %v", e.ID, p)
		}
		if e.SiteKind == "php" && !strings.Contains(strings.Join(p, " "), "veritabanı") {
			t.Errorf("%s: plan veritabanını söylemeli", e.ID)
		}
	}
}

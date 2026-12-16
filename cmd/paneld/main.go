package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/agent"
	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/ui"
	"github.com/bektos/bektos/internal/vuln"
)

// version: derleme sırasında -ldflags "-X main.version=..." ile verilir (Makefile VERSION); verilmezse "dev".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "sürümü yazıp çık")
	addr := flag.String("addr", "127.0.0.1:8443", "dinleme adresi")
	db := flag.String("db", "bektos.db", "SQLite dosyası")
	secure := flag.Bool("secure-cookies", false, "HTTPS arkasında true yapın")
	agentSock := flag.String("agent-socket", "", "panel-agent unix socket (boşsa dry-run: sunucuda hiçbir şey değişmez)")
	autoUpdate := flag.Bool("auto-update", true, "zafiyet veritabanını (bektoswp/NVD) günde bir otomatik güncelle")
	trustProxy := flag.Bool("trust-proxy", false, "Caddy arkasındaysa true: istemci IP'sini X-Forwarded-For'dan al (yalnızca loopback'ten gelen istekte)")
	setupTokenFile := flag.String("setup-token-file", "", "ilk kurulum belirteci dosyası (boşsa -db ile aynı dizinde setup-token); hiç kullanıcı yokken POST /api/v1/setup bu belirteci ister")
	proxySecretFile := flag.String("proxy-secret-file", "", "-trust-proxy için vekil sırrı dosyası (boşsa -db ile aynı dizinde proxy-secret); Caddy bunu X-Bektos-Proxy başlığıyla ekler, sırsız istekte X-Forwarded-For yok sayılır")
	autoBackup := flag.Bool("auto-backup", true, "zamanlaması olmayan tüm siteleri günde bir otomatik yedekle (site başına ayar yoksa son 7 yedek saklanır)")
	updateCheck := flag.Bool("update-check", true, "yeni sürüm var mı diye günde bir kez GitHub'ın herkese açık sürüm sayfasını oku (kimlik/alan adı göndermez); panel kendini güncellemez, yalnız bildirir")
	flag.Parse()
	if *showVersion {
		fmt.Println("paneld", version)
		return
	}

	st, err := store.Open(*db)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	// panel sırlarını (Cloudflare/asistan anahtarları, webhook, 2FA tohumları) SQLite'ta şifreli tut; anahtar -db yanındaki secrets.key
	secKey, err := store.LoadSecretKey(filepath.Join(filepath.Dir(*db), "secrets.key"))
	if err != nil {
		log.Fatal(err)
	}
	if err := st.SetSecretKey(secKey); err != nil {
		log.Fatal(err)
	}
	if n, err := st.MigrateSecrets(); err != nil {
		log.Fatal(err)
	} else if n > 0 {
		log.Printf("%d düz metin sır şifrelendi", n)
	}

	var prov sites.Provisioner = sites.DryRun{}
	if *agentSock != "" {
		prov = agent.Client{Socket: *agentSock}
	} else {
		log.Print("UYARI: dry-run modu, gerçek kurulum yapılmaz (-agent-socket verin)")
	}
	srv := api.New(st, prov)
	srv.SecureCookies = *secure
	srv.Version = version
	srv.UpdateCheck = *updateCheck && version != "dev"
	srv.TrustProxy = *trustProxy
	if *proxySecretFile == "" {
		*proxySecretFile = filepath.Join(filepath.Dir(*db), "proxy-secret")
	}
	if srv.TrustProxy {
		b, err := os.ReadFile(*proxySecretFile)
		if sec := strings.TrimSpace(string(b)); err == nil && len(sec) >= 16 {
			srv.ProxySecret = sec
		} else {
			log.Printf("UYARI: -trust-proxy açık ama vekil sırrı okunamadı (%s): X-Forwarded-For yok sayılacak, istemci adresi bağlantı adresidir", *proxySecretFile)
		}
	}
	if *setupTokenFile == "" {
		*setupTokenFile = filepath.Join(filepath.Dir(*db), "setup-token")
	}
	srv.SetupTokenFile = *setupTokenFile
	if made, err := srv.EnsureSetupToken(); err != nil {
		log.Printf("UYARI: kurulum belirteci hazırlanamadı (%s): %v", *setupTokenFile, err)
	} else if made {
		log.Printf("İlk yönetici için kurulum belirteci oluşturuldu: %s (dosyayı okuyun; panel kurulum ekranında istenir)", *setupTokenFile)
	}
	srv.PanelPort = api.PanelPort(*addr)
	srv.FeedPath = filepath.Join(filepath.Dir(*db), "vuln-feed.json")
	if u := os.Getenv("BEKTOS_VULN_FEED_URL"); u != "" {
		srv.FeedURL = u
	}
	if idx, err := vuln.LoadFile(srv.FeedPath); err == nil {
		srv.Vuln.Set(idx)
		log.Printf("zafiyet veritabanı yüklendi: %d kayıt", idx.Count)
	}

	if *autoUpdate {
		srv.StartAutoUpdate(24 * time.Hour)
	}

	srv.AutoBackup = *autoBackup && *agentSock != ""
	if srv.AutoBackup {
		srv.StartBackupSchedule(24 * time.Hour)
	}
	if *agentSock != "" {
		srv.StartWPPolicyScheduler() // WordPress güncelleme politikaları (her dakika bakar): yedek, güncelle, sağlık denetimi, bozulursa geri yükle
		srv.StartBackupScheduler()   // site başına zamanlamalar (her dakika bakar); kendi satırı olan site genel günlük yedeğe girmez
	}

	if srv.UpdateCheck {
		srv.StartVersionCheck(24 * time.Hour)
	}

	srv.StartMetrics()
	srv.StartWatch()

	mux := http.NewServeMux()
	mux.Handle("/api/", srv.Handler())
	mux.HandleFunc("GET /llms.txt", srv.LLMs())
	mux.Handle("/", ui.Handler())

	hs := &http.Server{Addr: *addr, Handler: mux,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 10 * time.Minute}
	log.Printf("bektOS paneld %s adresinde dinliyor", *addr)
	log.Fatal(hs.ListenAndServe())
}

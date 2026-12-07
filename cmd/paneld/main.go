package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/bektos/bektos/internal/agent"
	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/ui"
	"github.com/bektos/bektos/internal/vuln"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "dinleme adresi")
	db := flag.String("db", "bektos.db", "SQLite dosyası")
	secure := flag.Bool("secure-cookies", false, "HTTPS arkasında true yapın")
	agentSock := flag.String("agent-socket", "", "panel-agent unix socket (boşsa dry-run: sunucuda hiçbir şey değişmez)")
	autoUpdate := flag.Bool("auto-update", true, "zafiyet veritabanını (bektoswp/NVD) günde bir otomatik güncelle")
	trustProxy := flag.Bool("trust-proxy", false, "Caddy arkasındaysa true: istemci IP'sini X-Forwarded-For'dan al (yalnızca loopback'ten gelen istekte)")
	autoBackup := flag.Bool("auto-backup", true, "zamanlaması olmayan tüm siteleri günde bir otomatik yedekle (site başına ayar yoksa son 7 yedek saklanır)")
	flag.Parse()

	st, err := store.Open(*db)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	var prov sites.Provisioner = sites.DryRun{}
	if *agentSock != "" {
		prov = agent.Client{Socket: *agentSock}
	} else {
		log.Print("UYARI: dry-run modu, gerçek kurulum yapılmaz (-agent-socket verin)")
	}
	srv := api.New(st, prov)
	srv.SecureCookies = *secure
	srv.TrustProxy = *trustProxy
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

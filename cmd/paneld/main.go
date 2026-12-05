package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/bektos/bektos/internal/agent"
	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/ui"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "dinleme adresi")
	db := flag.String("db", "bektos.db", "SQLite dosyası")
	secure := flag.Bool("secure-cookies", false, "HTTPS arkasında true yapın")
	agentSock := flag.String("agent-socket", "", "panel-agent unix socket (boşsa dry-run: sunucuda hiçbir şey değişmez)")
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

	mux := http.NewServeMux()
	mux.Handle("/api/", srv.Handler())
	mux.Handle("/", ui.Handler())

	hs := &http.Server{Addr: *addr, Handler: mux,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second}
	log.Printf("bektOS paneld %s adresinde dinliyor", *addr)
	log.Fatal(hs.ListenAndServe())
}

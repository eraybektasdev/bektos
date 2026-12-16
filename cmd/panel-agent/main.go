// panel-agent: root helper. Listens on a unix socket; performs only typed operations.
package main

import (
	"flag"
	"log"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/bektos/bektos/internal/agent"
)

func main() {
	sock := flag.String("socket", agent.DefaultSocket, "unix socket yolu")
	group := flag.String("group", "bektos", "sokete erişebilecek grup")
	flag.Parse()
	if runtime.GOOS != "linux" {
		log.Fatal("panel-agent yalnızca Linux'ta çalışır")
	}
	if os.Geteuid() != 0 {
		log.Fatal("panel-agent root olarak çalışmalıdır")
	}
	if n := agent.TightenConfigModes(); n > 0 {
		log.Printf("%d Caddy/PHP-FPM yapılandırma dosyasının izni daraltıldı (0640)", n)
	}
	lin := &agent.Linux{H: agent.OSHost{}, LookupHost: net.DefaultResolver.LookupHost}
	if n := lin.CronReconcile(); n > 0 {
		log.Printf("%d sitenin zamanlı görevleri sınırlı (systemd-run) biçime çevrildi", n)
	}
	go lin.EgressSyncLoop(20 * time.Second)
	log.Printf("panel-agent %s üzerinde dinliyor", *sock)
	log.Fatal(agent.Serve(*sock, *group, lin))
}

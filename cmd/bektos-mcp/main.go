// bektos-mcp: MCP server (stdio) that lets AI agents manage a bektOS panel.
//
//	BEKTOS_URL=http://127.0.0.1:8443 BEKTOS_TOKEN=bk_... bektos-mcp
package main

import (
	"log"
	"os"
	"strings"

	"github.com/bektos/bektos/internal/mcp"
)

func main() {
	token := os.Getenv("BEKTOS_TOKEN")
	if !strings.HasPrefix(token, "bk_") {
		log.Fatal("BEKTOS_TOKEN gerekli (panelde Ayarlar → API token'ları bölümünden oluşturun)")
	}
	base := os.Getenv("BEKTOS_URL")
	if base == "" {
		base = "http://127.0.0.1:8443"
	}
	s := &mcp.Server{BaseURL: base, Token: token}
	if err := s.Serve(os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

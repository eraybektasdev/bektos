// bektoswp: builds and queries the bektOS WordPress vulnerability feed.
//
//	bektoswp build  -out feed.json [-offline] [-advisories dir]
//	bektoswp check  [-advisories dir]            validate community advisories
//	bektoswp lookup -feed feed.json plugin|theme|core SLUG VERSION
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/bektos/bektos/internal/bektoswp"
	"github.com/bektos/bektos/internal/vuln"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "kullanım: bektoswp build|check|lookup")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		out := fs.String("out", "bektoswp-feed.json", "çıktı dosyası")
		offline := fs.Bool("offline", false, "NVD'yi atla, yalnızca topluluk kayıtları")
		dir := fs.String("advisories", "", "topluluk kayıtları dizini (boşsa programa gömülü olanlar)")
		_ = fs.Parse(os.Args[2:])
		o := bektoswp.Options{SkipNVD: *offline, NVDKey: os.Getenv("NVD_API_KEY"), Log: func(s string) { log.Print(s) }}
		if *dir != "" {
			o.Advisories, o.AdvisoryDir = os.DirFS(*dir), "."
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		feed, err := bektoswp.Build(ctx, o)
		if err != nil {
			log.Fatal(err)
		}
		if err := feed.Write(*out); err != nil {
			log.Fatal(err)
		}
		n, by := feed.Stats()
		fmt.Printf("%d kayıt yazıldı: %s (nvd=%d, topluluk=%d)\n", n, *out, by["nvd"], by["community"])
	case "check":
		fs := flag.NewFlagSet("check", flag.ExitOnError)
		dir := fs.String("advisories", "internal/bektoswp/advisories", "topluluk kayıtları dizini")
		_ = fs.Parse(os.Args[2:])
		ads, err := bektoswp.LoadAdvisories(os.DirFS(*dir), ".")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%d kayıt geçerli\n", len(ads))
	case "lookup":
		fs := flag.NewFlagSet("lookup", flag.ExitOnError)
		feedPath := fs.String("feed", "bektoswp-feed.json", "besleme dosyası")
		_ = fs.Parse(os.Args[2:])
		a := fs.Args()
		if len(a) != 3 {
			log.Fatal("kullanım: lookup -feed dosya plugin|theme|core SLUG VERSION")
		}
		idx, err := vuln.LoadFile(*feedPath)
		if err != nil {
			log.Fatal(err)
		}
		hits := idx.Match(a[0], a[1], a[2])
		for _, e := range hits {
			fmt.Printf("%-18s %-8s %.1f  %s\n", e.ID, e.Rating, e.CVSS, e.Title)
		}
		fmt.Printf("%d eşleşme\n", len(hits))
	default:
		log.Fatal("bilinmeyen komut")
	}
}

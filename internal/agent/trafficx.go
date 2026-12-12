package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bektos/bektos/internal/sites"
)

// Site başına trafik toplama (bkz. docs/trafik.md). Panel imleç (son sayılan satırın zamanı) ve site alan adlarını verir;
// ajan erişim günlüğünün imleçten YENİ satırlarını sayar ve yalnız toplamları döndürür. IP, User-Agent ve sorgu dizgesi
// ajandan dışarı çıkmaz. Ajan durum tutmaz: aynı satır iki kez sayılmasın diye imleç panelde, toplamlarla aynı işlemde saklanır.

const (
	trafficPathsKeep  = 50   // gün başına site başına en çok yol (geri kalanı yalnız toplamda)
	trafficPathsMax   = 5000 // bir turda gün başına tutulan benzersiz yol (tarayıcı botlarına karşı bellek sınırı)
	trafficPathMaxLen = 200
	trafficHostsMax   = 10000
)

type trafficLine struct {
	TS      float64 `json:"ts"`
	Size    int64   `json:"size"`
	Status  int     `json:"status"`
	Request struct {
		Host string `json:"host"`
		URI  string `json:"uri"`
		// The panel's own uptime probe is not visitor traffic and must not inflate the counts.
		Headers struct {
			UA []string `json:"User-Agent"`
		} `json:"headers"`
	} `json:"request"`
}

type trafficAcc struct {
	b     sites.TrafficBucket
	paths map[string]*sites.TrafficPath
}

type trafficAgg struct {
	since   float64
	domains []string
	owners  map[string]string
	acc     map[[2]string]*trafficAcc
	last    float64
	oldest  float64 // dosyadaki en eski çözümlenebilir satır (imleç öncesi dahil)
	lines   int
}

func newTrafficAgg(since float64, domains []string) *trafficAgg {
	return &trafficAgg{since: since, domains: domains, owners: map[string]string{}, acc: map[[2]string]*trafficAcc{}}
}

// trafficPath: sorgu dizgesi ve parça atılır, denetim karakterleri temizlenir, uzunluk sınırlanır.
func trafficPath(uri string) string {
	if i := strings.IndexAny(uri, "?#"); i >= 0 {
		uri = uri[:i]
	}
	uri = strings.ToValidUTF8(uri, "")
	uri = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, uri)
	if uri == "" || uri[0] != '/' { // mutlak URI ("http://...") ya da "*" gibi biçimler
		if i := strings.Index(uri, "://"); i >= 0 {
			if j := strings.Index(uri[i+3:], "/"); j >= 0 {
				uri = uri[i+3+j:]
			} else {
				uri = "/"
			}
		} else {
			uri = "/"
		}
	}
	if utf8.RuneCountInString(uri) > trafficPathMaxLen {
		r := []rune(uri)
		uri = string(r[:trafficPathMaxLen]) + "…"
	}
	return uri
}

// add bir günlük metnini sayar (imleçten eski satırlar yalnız "en eski zaman" için okunur).
// Metin zaten bellekte olduğundan satırlar uzunluk sınırı olmadan ayrılır: Caddy satıra istek başlıklarını da yazdığından
// tek bir şişirilmiş başlıklı istek satırı 1 MiB'ı aşabilir; bufio.Scanner sınırı (ErrTooLong) o turda günlüğün geri kalanının
// sayılmamasına ve imlecin aynı satırda takılmasına yol açıyordu. Çözümlenemeyen satır (bozuk JSON) yalnız atlanır, sayım sürer.
func (g *trafficAgg) add(log string) {
	for rest := log; rest != ""; {
		line := rest
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = ""
		}
		g.addLine(line)
	}
}

// addLine counts one access-log line. The log is streamed line by line (runLines) because Run keeps only the first
// 1 MiB and last 4 KiB of its output: a busy server's log would otherwise lose the middle of the window silently.
func (g *trafficAgg) addLine(line string) {
	line = strings.TrimSuffix(line, "\r")
	if line == "" || line[0] != '{' {
		return
	}
	var a trafficLine
	if json.Unmarshal([]byte(line), &a) != nil || a.TS == 0 {
		return
	}
	if g.oldest == 0 || a.TS < g.oldest {
		g.oldest = a.TS
	}
	if a.TS <= g.since {
		return
	}
	g.lines++
	if len(a.Request.Headers.UA) > 0 && strings.HasPrefix(a.Request.Headers.UA[0], "bektOS-uptime") {
		if a.TS > g.last {
			g.last = a.TS
		}
		return
	}
	if a.TS > g.last {
		g.last = a.TS
	}
	host := a.Request.Host
	owner, ok := g.owners[host]
	if !ok {
		owner = sites.TrafficOwner(host, g.domains)
		if len(g.owners) < trafficHostsMax {
			g.owners[host] = owner
		}
	}
	if owner == "" {
		return
	}
	day := time.Unix(int64(a.TS), 0).UTC().Format("2006-01-02")
	k := [2]string{owner, day}
	x := g.acc[k]
	if x == nil {
		x = &trafficAcc{b: sites.TrafficBucket{Domain: owner, Day: day}, paths: map[string]*sites.TrafficPath{}}
		g.acc[k] = x
	}
	x.b.Requests++
	x.b.Bytes += a.Size
	switch {
	case a.Status >= 200 && a.Status < 300:
		x.b.S2xx++
	case a.Status >= 300 && a.Status < 400:
		x.b.S3xx++
	case a.Status >= 400 && a.Status < 500:
		x.b.S4xx++
	case a.Status >= 500 && a.Status < 600:
		x.b.S5xx++
	}
	p := trafficPath(a.Request.URI)
	pp := x.paths[p]
	if pp == nil {
		if len(x.paths) >= trafficPathsMax {
			return
		}
		pp = &sites.TrafficPath{Path: p}
		x.paths[p] = pp
	}
	pp.Requests++
	pp.Bytes += a.Size
}

func (g *trafficAgg) buckets() []sites.TrafficBucket {
	out := []sites.TrafficBucket{}
	for _, x := range g.acc {
		for _, p := range x.paths {
			x.b.Paths = append(x.b.Paths, *p)
		}
		sort.Slice(x.b.Paths, func(i, j int) bool {
			if x.b.Paths[i].Requests != x.b.Paths[j].Requests {
				return x.b.Paths[i].Requests > x.b.Paths[j].Requests
			}
			return x.b.Paths[i].Path < x.b.Paths[j].Path
		})
		if len(x.b.Paths) > trafficPathsKeep {
			x.b.Paths = x.b.Paths[:trafficPathsKeep]
		}
		out = append(out, x.b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Domain != out[j].Domain {
			return out[i].Domain < out[j].Domain
		}
		return out[i].Day < out[j].Day
	})
	return out
}

// rolledLog: dönmüş günlük dosyası adı (bektos-access-2026-12-06T10-11-12.345.log[.gz]) ve dönme zamanı.
var rolledLog = regexp.MustCompile(`^bektos-access-(\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2})(?:\.\d+)?\.log(?:\.gz)?$`)

// newestRolled en yeni dönmüş dosyayı ve dönme zamanını verir ("" = yok).
func newestRolled(ls string) (string, time.Time) {
	var best string
	var bt time.Time
	for _, n := range strings.Fields(ls) {
		m := rolledLog.FindStringSubmatch(n)
		if m == nil {
			continue
		}
		t, err := time.Parse("2006-01-02T15-04-05", m[1])
		if err != nil {
			continue
		}
		if best == "" || t.After(bt) {
			best, bt = n, t
		}
	}
	return best, bt
}

// extTrafficCollect: "traffic.collect". Str["since"] imleç (unix saniye, ondalıklı), Str["domains"] virgülle site alan adları.
func (l *Linux) extTrafficCollect(op sites.ExtOp) (sites.ExtResult, error) {
	ctx := context.Background()
	res := sites.TrafficCollect{Buckets: []sites.TrafficBucket{}}
	if res.Enabled = l.logEnabled(ctx); !res.Enabled {
		res.Note = "Erişim günlüğü kapalı."
		return jsonResult(res)
	}
	since, _ := strconv.ParseFloat(op.Str["since"], 64)
	if since < 0 {
		since = 0
	}
	res.Last = since
	var domains []string
	for _, d := range strings.Split(op.Str["domains"], ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			domains = append(domains, d)
		}
	}
	g := newTrafficAgg(since, domains)
	if err := runLines(ctx, l.H, "sh", []string{"-c", `tail -n "$1" -- "$2" | cut -c1-262144`, "sh", trafficLines, accessLogPath}, func(line string) error { g.addLine(line); return nil }); err != nil {
		res.Note = "Günlük okunamadı."
		return jsonResult(res)
	}
	if since > 0 && (g.oldest == 0 || g.oldest > since) {
		// günlük imleçten sonra döndü: en yeni dönmüş dosya imleçten sonrasını içeriyorsa onu da oku
		gap := true
		if ls, e := l.H.Run(ctx, "", "ls", "-1", "/var/log/caddy"); e == nil {
			if name, at := newestRolled(ls); name != "" && at.Unix() >= int64(since)-2 {
				before := g.oldest
				g.oldest = 0
				if e := runLines(ctx, l.H, "sh", []string{"-c", `gzip -dcf -- "$1" | cut -c1-262144`, "sh", "/var/log/caddy/" + name}, func(line string) error { g.addLine(line); return nil }); e == nil {
					if g.oldest == 0 || (before != 0 && before < g.oldest) {
						g.oldest = before
					}
					gap = g.oldest > since
				}
			}
		}
		res.Gap = gap
	}
	res.Buckets = g.buckets()
	res.Lines = g.lines
	if g.last > since {
		res.Last = g.last
	}
	return jsonResult(res)
}

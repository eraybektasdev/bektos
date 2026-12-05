package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const trafficLines = "300000" // newest lines read from the access log

type accessLine struct {
	TS      float64 `json:"ts"`
	Size    int64   `json:"size"`
	Status  int     `json:"status"`
	Request struct {
		Host string `json:"host"`
	} `json:"request"`
}

// aggregateTraffic sums Caddy JSON access-log lines per host and UTC day, keeping the last `days` days.
func aggregateTraffic(log string, now time.Time, days int) []sites.SiteTraffic {
	since := now.UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	type key struct{ host, day string }
	agg := map[key]*sites.TrafficDay{}
	hosts := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(log))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var a accessLine
		if json.Unmarshal(sc.Bytes(), &a) != nil || a.Request.Host == "" || a.TS == 0 {
			continue
		}
		host := strings.ToLower(a.Request.Host)
		if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i:], "]") {
			host = host[:i]
		}
		day := time.Unix(int64(a.TS), 0).UTC().Format("2006-01-02")
		if day < since {
			continue
		}
		d := agg[key{host, day}]
		if d == nil {
			d = &sites.TrafficDay{Day: day}
			agg[key{host, day}] = d
		}
		d.Requests++
		d.Bytes += a.Size
		if a.Status >= 500 {
			d.Errors++
		}
		hosts[host] = true
	}
	var out []sites.SiteTraffic
	for h := range hosts {
		st := sites.SiteTraffic{Domain: h, Days: []sites.TrafficDay{}}
		for i := days - 1; i >= 0; i-- {
			day := now.UTC().AddDate(0, 0, -i).Format("2006-01-02")
			d := sites.TrafficDay{Day: day}
			if x := agg[key{h, day}]; x != nil {
				d = *x
			}
			st.Days = append(st.Days, d)
			st.Requests += d.Requests
			st.Bytes += d.Bytes
			st.Errors += d.Errors
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Requests > out[j].Requests })
	return out
}

func (l *Linux) extTraffic(op sites.ExtOp) (sites.ExtResult, error) {
	ctx := context.Background()
	res := sites.TrafficResult{Enabled: l.logEnabled(ctx), Sites: []sites.SiteTraffic{}}
	if !res.Enabled {
		res.Note = "Erişim günlüğü kapalı; Güvenlik duvarı sayfasından “WordPress giriş koruması”nı açınca günlük tutulur ve istatistikler görünür."
		return jsonResult(res)
	}
	out, err := l.H.Run(ctx, "", "tail", "-n", trafficLines, accessLogPath)
	if err != nil {
		res.Note = "Günlük okunamadı."
		return jsonResult(res)
	}
	res.Sites = aggregateTraffic(out, time.Now(), 7)
	if op.Domain != "" {
		var f []sites.SiteTraffic
		for _, s := range res.Sites {
			if s.Domain == strings.ToLower(op.Domain) {
				f = append(f, s)
			}
		}
		res.Sites = f
	}
	if res.Sites == nil {
		res.Sites = []sites.SiteTraffic{}
	}
	return jsonResult(res)
}

var watchedServices = []string{"caddy", "mariadb", "postfix", "dovecot", "opendkim", "fail2ban", "nftables", "redis-server", "docker", "bektos", "bektos-agent"}

func (l *Linux) extServices() (sites.ExtResult, error) {
	ctx := context.Background()
	files, _ := l.H.Run(ctx, "", "systemctl", "list-unit-files", "--type=service", "--no-legend")
	have := map[string]bool{}
	var php []string
	for _, line := range strings.Split(files, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		n := strings.TrimSuffix(f[0], ".service")
		have[n] = true
		if strings.HasPrefix(n, "php") && strings.HasSuffix(n, "-fpm") {
			php = append(php, n)
		}
	}
	list := []string{}
	for _, n := range append(append([]string{}, watchedServices...), php...) {
		if have[n] {
			list = append(list, n)
		}
	}
	out := []sites.ServiceState{}
	for _, n := range list {
		o, _ := l.H.Run(ctx, "", "systemctl", "is-active", n)
		out = append(out, sites.ServiceState{Name: n, Active: strings.TrimSpace(o) == "active"})
	}
	return jsonResult(out)
}

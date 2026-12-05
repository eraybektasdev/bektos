package scan

import (
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/vuln"
)

const feed = `{"r1":{"id":"r1","title":"RCE in Foo","cve":"CVE-1","cvss":{"score":9.8,"rating":"Critical"},
 "software":[{"type":"plugin","slug":"foo","affected_versions":{"a":{"from_version":"*","from_inclusive":true,"to_version":"2.5.0","to_inclusive":true}},"patched_versions":["2.5.1"]}]}}`

func TestBuild(t *testing.T) {
	idx, err := vuln.ParseFeed(strings.NewReader(feed))
	if err != nil {
		t.Fatal(err)
	}
	info := sites.WPInfo{Core: "6.8", CoreUpdate: "6.9",
		Plugins:      []sites.WPItem{{Slug: "foo", Version: "2.0.0", Status: "active", UpdateVersion: "2.5.1"}, {Slug: "safe", Version: "1.0", Status: "active"}},
		CoreModified: []string{"wp-includes/x.php"},
		UploadsPHP:   []string{"wp-content/uploads/2026/shell.php"}}
	r := Build("a.com", info, idx, time.Unix(0, 0))
	if r.Findings[0].Severity != "critical" {
		t.Errorf("en ciddi bulgu başta olmalı: %+v", r.Findings[0])
	}
	kinds := map[string]int{}
	for _, f := range r.Findings {
		kinds[f.Kind]++
	}
	if kinds["vulnerability"] != 1 || kinds["webshell"] != 1 || kinds["integrity"] != 1 || kinds["outdated"] != 2 {
		t.Errorf("bulgu dağılımı hatalı: %v", kinds)
	}
	if !strings.Contains(r.Findings[0].Fix, "2.5.1") && !strings.Contains(r.Findings[1].Fix, "2.5.1") {
		t.Error("düzeltme sürümü önerilmeli")
	}
	if r.Score >= 40 {
		t.Errorf("ciddi bulgularla puan düşük olmalı: %d", r.Score)
	}
}

func TestBuildCleanSiteAndNoDB(t *testing.T) {
	r := Build("a.com", sites.WPInfo{Core: "6.9"}, nil, time.Now())
	if r.VulnDB != "missing" || len(r.Findings) != 1 || r.Findings[0].Severity != "info" {
		t.Errorf("veritabanı yoksa bilgi notu beklenirdi: %+v", r.Findings)
	}
	if r.Score != 100 {
		t.Errorf("temiz sitede puan 100 olmalı: %d", r.Score)
	}
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestUptimeHistory(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, sites.DryRun{})
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	st.CreateSite("b.example.com", "static", "active", 0, "", "")

	down := false
	srv.watch.probe = func(_ context.Context, d string) error {
		if d == "b.example.com" && down {
			return errors.New("HTTP 502 döndü")
		}
		return nil
	}
	now := time.Now()
	srv.watchOnce(now.Add(-4 * time.Minute))
	down = true
	for i := 3; i >= 0; i-- {
		srv.watchOnce(now.Add(-time.Duration(i) * time.Minute))
	}

	var all struct {
		Sites []uptimeRow `json:"sites"`
	}
	rr := do(t, h, "GET", "/api/v1/uptime", "", ck)
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	json.Unmarshal(rr.Body.Bytes(), &all)
	if len(all.Sites) != 2 || all.Sites[0].Domain != "b.example.com" || all.Sites[0].Up || all.Sites[0].Pct24 != 20 || all.Sites[1].Pct24 != 100 {
		t.Fatalf("kapalı site başta olmalı: %+v", all.Sites)
	}
	var one struct {
		Stats store.UptimeStats `json:"stats"`
	}
	rr = do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/uptime?days=7", a.ID), "", ck)
	json.Unmarshal(rr.Body.Bytes(), &one)
	if rr.Code != 200 || one.Stats.Checks != 5 || one.Stats.Pct != 100 || !one.Stats.Up {
		t.Fatalf("%d %+v", rr.Code, one.Stats)
	}
	if rr := do(t, h, "GET", "/api/v1/sites/9999/uptime", "", ck); rr.Code != 404 {
		t.Fatalf("%d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/uptime", "", nil); rr.Code != 401 {
		t.Fatalf("giriş gerekli: %d", rr.Code)
	}
}

package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func TestRedisBlockRoundTrip(t *testing.T) {
	c := redisCred{User: "site1", Pass: "pw"}
	conf := "<?php\n// x\n"
	with := withRedisBlock(conf, &c)
	if !strings.Contains(with, "WP_REDIS_PREFIX', 'site1:'") || !strings.HasPrefix(with, "<?php\n"+redisBegin) {
		t.Fatalf("%q", with)
	}
	if again := withRedisBlock(with, &c); again != with {
		t.Fatal("ikinci uygulama aynı sonucu vermeli")
	}
	if back := withRedisBlock(with, nil); back != conf {
		t.Fatalf("temiz geri dönmeli: %q", back)
	}
}

func TestRedisACLScopesSites(t *testing.T) {
	l := &Linux{}
	txt := l.redisACLText(redisSt{Admin: "adm", Sites: map[string]redisCred{"a.com": {User: "a1", Pass: "p"}}})
	if !strings.Contains(txt, "user a1 on >p ~a1:* ") || !strings.Contains(txt, "-@dangerous") {
		t.Fatal(txt)
	}
}

func TestWebmailVhostBlocksInternals(t *testing.T) {
	v := wmVhost("mail.example.com")
	for _, want := range []string{"mail.example.com {", wmMarker, "/config/*", "/logs/*", "respond @blocked 404", "php_fastcgi unix/" + wmSock} {
		if !strings.Contains(v, want) {
			t.Errorf("eksik: %s", want)
		}
	}
}

// cacheHost: a WordPress site whose wp-config.php is read as the site user; WriteFileOwned records the no-link write.
type cacheHost struct {
	*fakeHost
	cfg     string
	writes  []string
	written string
}

func (c *cacheHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	if name == "cat" && strings.HasSuffix(cmd, "/public/wp-config.php") { // a root read of the tenant's file: must never happen
		c.fakeHost.cmds = append(c.fakeHost.cmds, cmd)
		return "", errors.New("root cat of a tenant file")
	}
	if name == "runuser" && strings.HasSuffix(cmd, "-- cat -- /srv/sites/ornek.com/public/wp-config.php") {
		c.fakeHost.cmds = append(c.fakeHost.cmds, cmd)
		return c.cfg, nil
	}
	if name == "runuser" && strings.Contains(cmd, "redis status") {
		c.fakeHost.cmds = append(c.fakeHost.cmds, cmd)
		return "Status: Connected", nil
	}
	return c.fakeHost.Run(ctx, stdin, name, args...)
}

func (c *cacheHost) WriteFileOwned(base, path string, d []byte, _ os.FileMode, owner string) error {
	c.writes = append(c.writes, base+"|"+path+"|"+owner)
	c.written = string(d)
	return nil
}
func (c *cacheHost) MkdirOwned(string, string, os.FileMode, string) error { return nil }
func (c *cacheHost) MoveOut(string, string, string) error                 { return nil }

// wp-config.php is tenant-controlled (public/ or the file itself may be a link to another site's config): enabling
// the object cache reads it as the site user and writes it through the no-link descriptor chain, never as root.
func TestCacheEnableNeverReadsOrWritesWpConfigAsRoot(t *testing.T) {
	h := &cacheHost{fakeHost: newFake(), cfg: "<?php\n// cfg\n"}
	l := &Linux{H: h}
	if _, err := l.Cache("ornek.com", sites.CacheOp{Op: "enable"}); err != nil {
		t.Fatal(err)
	}
	id := ident("ornek.com")
	home := "/srv/sites/ornek.com"
	if len(h.writes) != 1 || h.writes[0] != home+"|"+home+"/public/wp-config.php|"+id {
		t.Fatalf("writes %v", h.writes)
	}
	if !strings.Contains(h.written, redisBegin) {
		t.Fatalf("redis block not written: %q", h.written)
	}
	if _, ok := h.files[home+"/public/wp-config.php"]; ok {
		t.Fatal("wp-config.php written with the plain root WriteFile")
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "cat -- "+home+"/public/") {
			t.Fatalf("root cat of a tenant file: %s", c)
		}
		if strings.HasPrefix(c, "chown ") && strings.Contains(c, home+"/public") || strings.HasPrefix(c, "chmod ") && strings.Contains(c, home+"/public") {
			t.Fatalf("root chown/chmod on a tenant path: %s", c)
		}
	}
	if !h.has("runuser -u " + id + " -- cat -- " + home + "/public/wp-config.php") {
		t.Fatalf("config not read as the site user: %v", h.cmds)
	}
}

// Turning the cache off also touches wp-content/object-cache.php: look at it and remove it as the site user, never as
// root (wp-content, or the drop-in itself, may be a link the tenant planted), and drop the ACL as the owner too.
func TestCacheDisableAndEnableTouchTenantTreeOnlyAsSiteUser(t *testing.T) {
	for _, op := range []string{"disable", "enable"} {
		h := &cacheHost{fakeHost: newFake(), cfg: "<?php\n" + redisBegin + "\n// x\n" + redisEnd + "\n"}
		if op == "enable" {
			h.cfg = "<?php\n// cfg\n"
		}
		if _, err := (&Linux{H: h}).Cache("ornek.com", sites.CacheOp{Op: op}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		id := ident("ornek.com")
		sawDropin := false
		for _, c := range h.cmds {
			if !strings.Contains(c, "/srv/sites/ornek.com/") || strings.HasPrefix(c, "runuser -u "+id+" -- ") {
				continue
			}
			if strings.HasPrefix(c, "test ") { // kind probes (.kind, wp-config.php existence) do not follow the tenant's data
				continue
			}
			t.Errorf("%s: root command on the tenant tree: %s", op, c)
		}
		if op == "disable" {
			for _, c := range h.cmds {
				if strings.Contains(c, "object-cache.php") {
					sawDropin = true
				}
			}
			if !sawDropin {
				t.Fatal("disable must look at the drop-in")
			}
		}
		if !h.has("runuser -u " + id + " -- setfacl -P -x u:caddy /srv/sites/ornek.com/public/wp-config.php") {
			t.Errorf("%s: ACL must be dropped as the owner: %v", op, h.cmds)
		}
	}
}

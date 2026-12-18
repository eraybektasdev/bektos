package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

const (
	redisStateDir = "/var/lib/bektos/redis" // root-only: the admin password and each site's credentials
	redisState    = redisStateDir + "/state.json"
	redisACL      = "/etc/redis/bektos-users.acl"
	redisInc      = "/etc/redis/bektos.conf"
	redisMain     = "/etc/redis/redis.conf"
	redisBegin    = "// BEGIN bektOS redis"
	redisEnd      = "// END bektOS redis"
)

type redisCred struct{ User, Pass string }
type redisSt struct {
	Admin string
	Sites map[string]redisCred
}

func (l *Linux) redisLoad(ctx context.Context) redisSt {
	st := redisSt{Sites: map[string]redisCred{}}
	if out, e := l.H.Run(ctx, "", "cat", "--", redisState); e == nil {
		_ = json.Unmarshal([]byte(out), &st)
	}
	if st.Sites == nil {
		st.Sites = map[string]redisCred{}
	}
	return st
}

func wpRedisBlock(c redisCred) string {
	return redisBegin + "\n" +
		"define('WP_REDIS_HOST', '127.0.0.1');\n" +
		"define('WP_REDIS_PORT', 6379);\n" +
		"define('WP_REDIS_PASSWORD', ['" + c.User + "', '" + c.Pass + "']);\n" +
		"define('WP_REDIS_PREFIX', '" + c.User + ":');\n" +
		"define('WP_REDIS_SELECTIVE_FLUSH', true);\n" + // the site login cannot FLUSHDB; flush only this prefix
		"define('WP_REDIS_DATABASE', 0);\n" +
		"define('WP_REDIS_TIMEOUT', 1);\n" +
		"define('WP_REDIS_READ_TIMEOUT', 1);\n" +
		redisEnd + "\n"
}

// withRedisBlock puts the block right after the opening <?php tag (replacing an older block); without=true removes it.
func withRedisBlock(conf string, c *redisCred) string {
	if i := strings.Index(conf, redisBegin); i >= 0 {
		if j := strings.Index(conf, redisEnd); j > i {
			end := j + len(redisEnd)
			if end < len(conf) && conf[end] == '\n' {
				end++
			}
			conf = conf[:i] + conf[end:]
		}
	}
	if c == nil {
		return conf
	}
	k := strings.Index(conf, "<?php")
	if k < 0 {
		return conf
	}
	k += len("<?php")
	if k < len(conf) && conf[k] == '\n' {
		k++
	} else {
		return conf[:k] + "\n" + wpRedisBlock(*c) + conf[k:]
	}
	return conf[:k] + wpRedisBlock(*c) + conf[k:]
}

func (l *Linux) redisACLText(st redisSt) string {
	var b strings.Builder
	b.WriteString("user default on >" + st.Admin + " ~* &* +@all\n")
	ids := make([]string, 0, len(st.Sites))
	for _, c := range st.Sites {
		ids = append(ids, c.User)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, c := range st.Sites {
			if c.User == id {
				// the key pattern keeps every site inside its own prefix; admin and destructive commands are off
				b.WriteString("user " + id + " on >" + c.Pass + " ~" + id + ":* &* +@all -@admin -@dangerous +info +ping\n")
			}
		}
	}
	return b.String()
}

// redisApply writes the ACL file and makes Redis load it (ACL LOAD keeps cached data; a restart is the fallback).
func (l *Linux) redisApply(ctx context.Context, st redisSt, firstTime bool) error {
	if e := l.H.WriteFile(redisACL, []byte(l.redisACLText(st)), 0o640); e != nil {
		return e
	}
	_, _ = l.H.Run(ctx, "", "chown", "root:redis", redisACL)
	_, _ = l.H.Run(ctx, "", "chmod", "0640", redisACL)
	if !firstTime {
		if _, e := l.H.Run(ctx, "AUTH default "+st.Admin+"\nACL LOAD\n", "redis-cli", "--no-auth-warning"); e == nil {
			return nil
		}
	}
	_, e := l.H.Run(ctx, "", "systemctl", "restart", "redis-server")
	return e
}

func (l *Linux) ensureRedis(ctx context.Context, st *redisSt, add func(string)) (first bool, err error) {
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }
	if e := run("test", "-x", "/usr/bin/redis-server"); e != nil {
		if rhelFamily {
			return false, rhelUnsupported("Redis nesne önbelleği")
		}
		if e := run("env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "redis-server", "php-redis"); e != nil {
			return false, fmt.Errorf("Redis kurulamadı: %s", shortErr(e))
		}
		add("Redis ve php-redis kuruldu")
	}
	if st.Admin == "" {
		admin, e := randHex(16)
		if e != nil {
			return false, e
		}
		st.Admin = admin
		first = true
		if e := run("install", "-d", "-m", "0700", "-o", "root", "-g", "root", redisStateDir); e != nil {
			return false, e
		}
	}
	conf := "# bektOS tarafından üretilir.\nbind 127.0.0.1 -::1\nport 6379\nprotected-mode yes\naclfile " + redisACL + "\nmaxmemory 256mb\nmaxmemory-policy allkeys-lru\n"
	cur, e := l.H.Run(ctx, "", "cat", "--", redisInc)
	if e != nil || cur != conf {
		if e := l.H.WriteFile(redisInc, []byte(conf), 0o644); e != nil {
			return false, e
		}
		first = true
	}
	if main, e := l.H.Run(ctx, "", "cat", "--", redisMain); e == nil && !strings.Contains(main, "include "+redisInc) {
		if e := l.H.WriteFile(redisMain, []byte(strings.TrimRight(main, "\n")+"\n\ninclude "+redisInc+"\n"), 0o640); e != nil {
			return false, e
		}
		_, _ = l.H.Run(ctx, "", "chown", "redis:redis", redisMain)
		first = true
	}
	return first, nil
}

func (l *Linux) saveRedisState(ctx context.Context, st redisSt) error {
	b, _ := json.Marshal(st)
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0700", "-o", "root", "-g", "root", redisStateDir); e != nil {
		return e
	}
	return l.H.WriteFile(redisState, b, 0o600)
}

// Cache turns the WordPress object cache (Redis Object Cache plugin on a per-site, key-prefixed Redis login) on and off.
func (l *Linux) Cache(domain string, op sites.CacheOp) (res sites.CacheResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	defer l.lockSite(domain)()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("önbellek yalnızca WordPress siteleri için")
	}
	if err = l.guardSuspended(ctx, domain); err != nil {
		return res, err
	}
	public := home + "/public"
	cfg := public + "/wp-config.php"
	add := func(m string) { res.Steps = append(res.Steps, m) }
	run := func(n string, a ...string) error { _, e := l.H.Run(ctx, "", n, a...); return e }
	wp := func(args ...string) (string, error) {
		return l.H.Run(ctx, "", "runuser", append([]string{"-u", id, "--", "wp", "--path=" + public, "--skip-themes"}, args...)...)
	}
	// wp-content is tenant-controlled: look at and remove the drop-in as the site user, so a link (wp-content or
	// object-cache.php itself) can never aim root's grep/rm at another site's or a system file
	asSite := func(n string, a ...string) (string, error) {
		return l.H.Run(ctx, "", "runuser", append([]string{"-u", id, "--", n}, a...)...)
	}
	writeCfg := func(c *redisCred) error {
		// public/ and wp-config.php belong to the tenant: read as the site user and write through the no-link chain,
		// so a link at either name can neither make root read another site's config nor hand a file over to the tenant
		cur, e := l.readAsSite(ctx, id, cfg)
		if e != nil {
			return e
		}
		n := withRedisBlock(cur, c)
		if n == cur {
			return nil
		}
		if e := l.writeOwned(ctx, home, cfg, []byte(n), 0o640, id); e != nil {
			return e
		}
		_ = l.dropWebACL(ctx, id, cfg)
		return nil
	}
	st := l.redisLoad(ctx)
	res.RedisInstalled = run("test", "-x", "/usr/bin/redis-server") == nil

	switch op.Op {
	case "status":
	case "enable":
		first, e := l.ensureRedis(ctx, &st, add)
		if e != nil {
			return res, e
		}
		cred, ok := st.Sites[domain]
		if !ok {
			pass, e := randHex(16)
			if e != nil {
				return res, e
			}
			cred = redisCred{User: id, Pass: pass}
		}
		st.Sites[domain] = cred
		if e := l.saveRedisState(ctx, st); e != nil {
			return res, e
		}
		if e := l.redisApply(ctx, st, first); e != nil {
			return res, fmt.Errorf("Redis ayarı uygulanamadı: %s", shortErr(e))
		}
		undo := func() {
			_ = writeCfg(nil)
			if out, _ := asSite("grep", "-l", "Redis Object Cache", "--", public+"/wp-content/object-cache.php"); strings.TrimSpace(out) != "" {
				_, _ = asSite("rm", "-f", "--", public+"/wp-content/object-cache.php")
			}
			delete(st.Sites, domain)
			_ = l.saveRedisState(ctx, st)
			_ = l.redisApply(ctx, st, false)
		}
		if out, e := l.H.Run(ctx, "", "php", "-r", `echo extension_loaded("redis")?"1":"0";`); e != nil || strings.TrimSpace(out) != "1" {
			if rhelFamily {
				undo()
				return res, rhelUnsupported("Redis nesne önbelleği")
			}
			if e := run("env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_SUSPEND=1", "apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "php-redis"); e != nil {
				undo()
				return res, fmt.Errorf("php-redis kurulamadı: %s", shortErr(e))
			}
			if v := l.poolVersion(ctx, id); v != "" {
				_ = l.reloadPHP(ctx, v)
			}
		}
		if e := writeCfg(&cred); e != nil {
			undo()
			return res, fmt.Errorf("wp-config.php yazılamadı: %s", shortErr(e))
		}
		add("wp-config.php'ye Redis bağlantısı eklendi")
		if _, e := wp("plugin", "is-installed", "redis-cache"); e != nil {
			if _, e := wp("plugin", "install", "redis-cache", "--activate"); e != nil {
				undo()
				return res, fmt.Errorf("Redis Object Cache eklentisi kurulamadı: %s", shortErr(e))
			}
			add("Redis Object Cache eklentisi kuruldu")
		} else if _, e := wp("plugin", "activate", "redis-cache"); e != nil {
			undo()
			return res, fmt.Errorf("eklenti etkinleştirilemedi: %s", shortErr(e))
		}
		// `wp redis enable` issues FLUSHDB, which the site's restricted login may not run; installing the drop-in directly is what it does otherwise.
		dropin := public + "/wp-content/object-cache.php"
		if _, e := l.H.Run(ctx, "", "runuser", "-u", id, "--", "cp", "-f", "--", public+"/wp-content/plugins/redis-cache/includes/object-cache.php", dropin); e != nil {
			undo()
			return res, fmt.Errorf("önbellek açılamadı: %s", shortErr(e))
		}
		if out, _ := wp("redis", "status"); !strings.Contains(out, "Connected") {
			undo()
			return res, fmt.Errorf("Redis'e bağlanılamadı, değişiklik geri alındı")
		}
		add("nesne önbelleği açıldı")
	case "disable":
		if out, _ := asSite("grep", "-l", "Redis Object Cache", "--", public+"/wp-content/object-cache.php"); strings.TrimSpace(out) != "" {
			_, _ = asSite("rm", "-f", "--", public+"/wp-content/object-cache.php")
		}
		if e := writeCfg(nil); e != nil {
			return res, e
		}
		if _, ok := st.Sites[domain]; ok {
			delete(st.Sites, domain)
			_ = l.saveRedisState(ctx, st)
			_ = l.redisApply(ctx, st, false)
		}
		add("nesne önbelleği kapatıldı")
	case "flush":
		if _, e := wp("cache", "flush"); e != nil {
			return res, fmt.Errorf("önbellek temizlenemedi: %s", shortErr(e))
		}
		add("önbellek temizlendi")
	default:
		return res, fmt.Errorf("bilinmeyen işlem")
	}

	if cur, e := l.readAsSite(ctx, id, cfg); e == nil {
		res.Enabled = strings.Contains(cur, redisBegin)
	}
	if res.Enabled {
		if out, _ := wp("redis", "status"); strings.Contains(out, "Connected") {
			res.Connected = true
		}
	}
	return res, nil
}

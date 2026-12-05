package agent

import (
	"strings"
	"testing"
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

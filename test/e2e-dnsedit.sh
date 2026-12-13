#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh); wp.localhost WordPress sitesi var sayılır. Çıktı: e2e-dnsedit.out
# DNS kayıt düzenleme, toplu ekleme ve site DNS göstergesi. Gerçek Cloudflare yok: paneld ikilisi api.cloudflare.com'a
# gidiyor; bu betik geçici olarak api.cloudflare.com'u 127.0.0.1'e yönlendirir, kendi imzalı sertifikasını güvenilir
# yapar ve 443'te sahte bir Cloudflare API'si çalıştırır (Caddy bu süre durdurulur, panele 8443'ten ulaşılır).
# Bitişte (hata olsa da) hosts, sertifika ve Caddy eski haline döner.
set -u
cd /tmp
W=/tmp/dnsedit; rm -rf $W; mkdir -p $W
H='Content-Type: application/json'
B=http://localhost:8443
cleanup() {
  [ -n "${FAKE_PID:-}" ] && kill $FAKE_PID 2>/dev/null
  grep -v 'api\.cloudflare\.com' /etc/hosts > $W/hosts.new; cat $W/hosts.new > /etc/hosts  # /etc/hosts bind-mount: sed -i çalışmaz
  rm -f /usr/local/share/ca-certificates/e2e-cf.crt; update-ca-certificates --fresh >/dev/null 2>&1
  systemctl restart bektos; systemctl start caddy
}
trap cleanup EXIT

# --- sahte Cloudflare (durumlu): bölge example.test, kayıtlar bellekte ---
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=api.cloudflare.com -addext "subjectAltName=DNS:api.cloudflare.com" -keyout $W/k.pem -out $W/c.pem 2>/dev/null
cp $W/c.pem /usr/local/share/ca-certificates/e2e-cf.crt; update-ca-certificates >/dev/null 2>&1
echo "127.0.0.1 api.cloudflare.com" >> /etc/hosts
cat > $W/fake.py <<'PY'
import json, ssl, sys
from http.server import BaseHTTPRequestHandler, HTTPServer
ZID = "a" * 32
recs = [{"id": "b" * 32, "type": "A", "name": "example.test", "content": "1.1.1.1", "ttl": 1, "proxied": False},
        {"id": "c" * 32, "type": "A", "name": "wp.localhost", "content": "198.51.100.77", "ttl": 1, "proxied": True}]
nxt = [0]
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, ok, result=None, err=None, code=200):
        b = json.dumps({"success": ok, "result": result, "errors": [{"message": err}] if err else []}).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def body(self):
        n = int(self.headers.get("Content-Length") or 0)
        return json.loads(self.rfile.read(n) or b"{}")
    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer e2e-token": return self.send(False, err="Invalid token", code=403)
        p = self.path.split("?")[0]
        if p == "/client/v4/user/tokens/verify": return self.send(True, {"status": "active"})
        if p == "/client/v4/zones": return self.send(True, [{"id": ZID, "name": "example.test"}, {"id": "d" * 32, "name": "localhost"}])
        if p == "/client/v4/zones/%s/dns_records" % ZID: return self.send(True, recs)
        if p == "/client/v4/zones/%s/dns_records" % ("d" * 32): return self.send(True, [r for r in recs if r["name"].endswith("localhost")])
        self.send(False, err="not found", code=404)
    def do_POST(self):
        if self.headers.get("Authorization") != "Bearer e2e-token": return self.send(False, err="Invalid token", code=403)
        b = self.body()
        if b.get("content") == "reject.me": return self.send(False, err="Record content rejected by fake", code=400)
        nxt[0] += 1; b["id"] = "%032x" % (0xe0000 + nxt[0]); recs.append(b); self.send(True, b)
    def do_PUT(self):
        if self.headers.get("Authorization") != "Bearer e2e-token": return self.send(False, err="Invalid token", code=403)
        b = self.body(); rid = self.path.split("/")[-1]
        for i, r in enumerate(recs):
            if r["id"] == rid: b["id"] = rid; recs[i] = b; return self.send(True, b)
        self.send(False, err="Record does not exist", code=404)
    def do_DELETE(self):
        rid = self.path.split("/")[-1]
        recs[:] = [r for r in recs if r["id"] != rid]; self.send(True, {"id": rid})
srv = HTTPServer(("127.0.0.1", 443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain(sys.argv[1], sys.argv[2])
srv.socket = ctx.wrap_socket(srv.socket, server_side=True); srv.serve_forever()
PY
systemctl stop caddy
python3 $W/fake.py $W/c.pem $W/k.pem & FAKE_PID=$!
systemctl restart bektos
for i in $(seq 1 20); do curl -s -o /dev/null localhost:8443/ && break; sleep 1; done
sleep 1

curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
code() { curl -s -m 60 -o /dev/null -w '%{http_code}' -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
Z=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa; RID=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
echo "=== 1) Cloudflare bağlı değilken: dns-check çalışır (sunucu IP'si önceki çalıştırmadan kalmışsa ok, yoksa unknown), düzenleme/toplu 400"
api $B/api/v1/sites/$SID/dns-check | J "(d['status'],[ (r['domain'],r['status']) for r in d['rows']])"
echo "düzenle: $(code -X PUT -d '{"type":"A","name":"example.test","content":"1.2.3.4","ttl":1}' $B/api/v1/dns/zones/$Z/records/$RID) toplu: $(code -X POST -d '{"records":[{"type":"TXT","name":"a","content":"b","ttl":1}]}' $B/api/v1/dns/zones/$Z/bulk)"

echo "=== 2) Cloudflare bağla (sahte API'ye karşı gerçek TLS) ve sunucu IP'si ::1"
api -X PUT -d '{"token":"e2e-token","server_ip":"::1"}' $B/api/v1/dns | J "d"
echo "=== 3) dns-check: wp.localhost -> ::1 (/etc/hosts) sunucu IP'siyle eşleşir; www yok; Cloudflare kaydı proxied"
api $B/api/v1/sites/$SID/dns-check | J "(d['status'],d['server_ip'],[(r['domain'],r['status'],r['addrs']) for r in d['rows']])"
echo "=== 4) sunucu IP'sini başka değere çek -> uyuşmuyor; wp.localhost için Cloudflare'de proxy açık kayıt -> proxied"
api -X PUT -d '{"server_ip":"203.0.113.9"}' $B/api/v1/dns >/dev/null
api $B/api/v1/sites/$SID/dns-check | J "(d['status'],d['rows'][0]['note'])"
api -X PUT -d '{"server_ip":"::1"}' $B/api/v1/dns >/dev/null
echo "=== 5) kayıt düzenle: geçersiz 400, olmayan 404, geçerli 200"
for body in '{"type":"A","name":"example.test","content":"nope","ttl":1}' '{"type":"SOA","name":"x","content":"x","ttl":1}' '{"type":"MX","name":"example.test","content":"mx.example.test","ttl":1}'; do printf '%s -> ' "$body"; code -X PUT -d "$body" $B/api/v1/dns/zones/$Z/records/$RID; echo; done
printf 'olmayan kayıt -> '; code -X PUT -d '{"type":"A","name":"example.test","content":"2.2.2.2","ttl":300}' $B/api/v1/dns/zones/$Z/records/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee; echo
api -X PUT -d '{"type":"A","name":"@","content":"2.2.2.2","ttl":300,"proxied":false}' $B/api/v1/dns/zones/$Z/records/$RID | J "(d.get('error') or (d['name'],d['content'],d['ttl']))"
echo "listede: $(api $B/api/v1/dns/zones/$Z/records | J "[(r['content'],r['ttl']) for r in d if r['id']=='$RID']")"
echo "denetim: $(api "$B/api/v1/audit?action=dns.update" | J "[e['detail'] for e in (d['items'] if isinstance(d,dict) else d) if e['action']=='dns.update'][:1]")"
echo "=== 6) toplu: önizleme yazmaz, geçersizse uygulanmaz, uygula, tekrar -> atlanır"
BATCH='[{"type":"A","name":"example.test","content":"2.2.2.2","ttl":300},{"type":"A","name":"www","content":"2.2.2.2","ttl":300},{"type":"MX","name":"@","content":"mx.example.test","ttl":1,"priority":10},{"type":"TXT","name":"_dmarc","content":"v=DMARC1; p=none","ttl":1},{"type":"TXT","name":"WWW.example.test.","content":"x","ttl":1},{"type":"TXT","name":"dup","content":"y","ttl":1},{"type":"TXT","name":"dup","content":"y","ttl":1}]'
N0=$(api $B/api/v1/dns/zones/$Z/records | J "len(d)")
api -X POST -d "{\"dry_run\":true,\"records\":$BATCH}" $B/api/v1/dns/zones/$Z/bulk | J "(d['planned'],d['skipped'],d['invalid'],[r['status'] for r in d['results']])"
echo "önizleme sonrası kayıt sayısı aynı: $N0 / $(api $B/api/v1/dns/zones/$Z/records | J "len(d)")"
printf 'geçersiz içerikli toplu -> '; code -X POST -d '{"records":[{"type":"TXT","name":"ok1","content":"v","ttl":1},{"type":"A","name":"bad","content":"x","ttl":1}]}' $B/api/v1/dns/zones/$Z/bulk; echo
echo "yazılmadı: $(api $B/api/v1/dns/zones/$Z/records | J "len([r for r in d if r['name'].startswith('ok1')])") (0 beklenir)"
printf '101 kayıt -> '; code -X POST -d "$(python3 -c "import json;print(json.dumps({'records':[{'type':'TXT','name':'t%d'%i,'content':'v','ttl':1} for i in range(101)]}))")" $B/api/v1/dns/zones/$Z/bulk; echo
api -X POST -d "{\"records\":$BATCH}" $B/api/v1/dns/zones/$Z/bulk | J "(d['created'],d['skipped'],d['failed'],[r['status'] for r in d['results']])"
echo "tekrar: $(api -X POST -d "{\"records\":$BATCH}" $B/api/v1/dns/zones/$Z/bulk | J "(d['created'],d['skipped'])")"
echo "Cloudflare'in reddettiği kayıt: $(api -X POST -d '{"records":[{"type":"TXT","name":"good1","content":"ok","ttl":1},{"type":"TXT","name":"bad1","content":"reject.me","ttl":1}]}' $B/api/v1/dns/zones/$Z/bulk | J "(d['created'],d['failed'],[r['status'] for r in d['results']])")"
echo "denetim: $(api "$B/api/v1/audit?action=dns.bulk" | J "[e['detail'] for e in (d['items'] if isinstance(d,dict) else d) if e['action']=='dns.bulk'][:2]")"
echo "=== 7) token yazamaz, okuyabilir"
TK=$(api -X POST -d '{"name":"e2e-dns","scope":"full"}' $B/api/v1/tokens | J "d['token']")
tcode() { curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TK" -H "$H" -H 'X-Requested-With: x' "$@"; }
printf 'PUT -> '; tcode -X PUT -d '{"type":"A","name":"a","content":"1.2.3.4","ttl":1}' $B/api/v1/dns/zones/$Z/records/$RID; echo
printf 'bulk -> '; tcode -X POST -d '{"records":[{"type":"TXT","name":"a","content":"b","ttl":1}]}' $B/api/v1/dns/zones/$Z/bulk; echo
printf 'dns-check -> '; tcode $B/api/v1/sites/$SID/dns-check; echo
TID=$(api $B/api/v1/tokens | J "next(t['id'] for t in d if t['name']=='e2e-dns')"); api -o /dev/null -X DELETE $B/api/v1/tokens/$TID
echo "=== 8) arayüz: yeni ekran gömülü pakette"
PG=$(curl -s $B/ | grep -o '_next/static/chunks/app/page-[a-z0-9]*.js' | head -1); echo "ekran paketi: $(curl -s $B/$PG | grep -c 'DNS kayıt d.xfczenleyici') (1 beklenir)"
echo "=== temizlik: Cloudflare bağlantısı kaldır"
api -X DELETE $B/api/v1/dns | J "d"

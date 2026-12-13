#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). YENİ bayi (reseller) rolü: bayinin kendi müşterilerini ve
# sitelerini yönetmesi, kotalar (müşteri/site), bayiler arası yalıtım, yönetici uçlarının kapalılığı, "adına gir" sınırları.
# Eski paket/impersonate akışı test/e2e-reseller.sh'tadır; burada tekrarlanmaz. Kaynaklar: internal/api/resellers.go,
# resellers_ui_guard_test.go, perms_matrix_test.go. Her şey e2ers2* adlarıyla açılır ve trap ile silinir; parolalar
# her çalıştırmada rastgele üretilir, hiçbir yere yazılmaz.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
T=$(mktemp -d /tmp/e2ers2.XXXXXX)
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ADM="$T/adm"
APW=correct-horse-battery
login() { # jar kullanıcı parola -> HTTP kodu
  curl $CO -s -m 60 -o /dev/null -w '%{http_code}' -c "$1" -H "$H" -d "{\"username\":\"$2\",\"password\":\"$3\"}" $B/api/v1/login
}
# as JAR [curl argümanları]: gövde; cd JAR [argümanlar]: yalnız HTTP kodu
as() { local j=$1; shift; curl $CO -s -m 590 -b "$j" -c "$j" -H "$H" -H 'X-Requested-With: x' "$@"; }
cd_() { local j=$1; shift; curl $CO -s -m 590 -o /dev/null -w '%{http_code}' -b "$j" -c "$j" -H "$H" -H 'X-Requested-With: x' "$@"; }
api() { as "$ADM" "$@"; }
FAIL=0; N=0
ok() { N=$((N+1)); if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
has() { N=$((N+1)); if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; else echo "FAIL $1: '$3' bulunamadı: $(printf '%s' "$2" | head -c 200)"; FAIL=$((FAIL+1)); fi; }
uid() { api $B/api/v1/users | J "([u['id'] for u in d if u['username']=='$1'] or [''])[0]"; }
sid() { api $B/api/v1/sites | J "([x['id'] for x in d if x['domain']=='$1'] or [''])[0]"; }

sweep() { # e2ers2* sitelerini, müşterilerini ve bayilerini (bu sırayla) siler
  login "$ADM" admin "$APW" >/dev/null
  for i in $(api $B/api/v1/sites | J "' '.join(str(x['id']) for x in d if x['domain'].startswith('e2ers2'))"); do api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$(api $B/api/v1/sites | J "next((x['domain'] for x in d if x['id']==$i),'')")" >/dev/null; done
  for r in client reseller; do
    for i in $(api $B/api/v1/users | J "' '.join(str(u['id']) for u in d if u['username'].startswith('e2ers2') and u['role']=='$r')"); do api -X DELETE $B/api/v1/users/$i >/dev/null; done
  done
}
left() { api $B/api/v1/users | J "len([u for u in d if u['username'].startswith('e2ers2')])"; api $B/api/v1/sites | J "len([x for x in d if x['domain'].startswith('e2ers2')])"; }
cleanup() { trap - EXIT; sweep; sweep; local n; n=$(left 2>/dev/null | tr '\n' ' '); case "$n" in "0 0 ") ;; *) echo "UYARI: temizlikten sonra artık kayıt kaldı (kullanıcı site): $n; elle silin (e2ers2*)";; esac; rm -rf "$T"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
sweep

SFX=$(date +%s)
pw() { echo "rs2-$(head -c 24 /dev/urandom | base64 | tr -dc 'a-z0-9' | head -c 16)"; }
PA=$(pw); PB=$(pw); PC1=$(pw); PC2=$(pw); PCB=$(pw)
RA=e2ers2a$SFX; RB=e2ers2b$SFX; C1=e2ers2c1$SFX; C2=e2ers2c2$SFX; CB=e2ers2cb$SFX
DA1=e2ers2a1-$SFX.localhost; DA2=e2ers2a2-$SFX.localhost; DA3=e2ers2a3-$SFX.localhost; DB1=e2ers2b1-$SFX.localhost
JA="$T/ra"; JB="$T/rb"; J1="$T/c1"; JBC="$T/cb"; JIMP="$T/imp"

echo "=== yönetici: bayi oluşturma ve doğrulama"
ok "bayi: kota alanı eksik 400" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\"}" $B/api/v1/resellers)" 400
ok "bayi: kısa parola 400" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"kisa\",\"max_sites\":1,\"max_clients\":1,\"disk_mb\":0,\"traffic_gb\":0}" $B/api/v1/resellers)" 400
ok "bayi: negatif kota 400" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\",\"max_sites\":-1,\"max_clients\":1,\"disk_mb\":0,\"traffic_gb\":0}" $B/api/v1/resellers)" 400
ok "bayi: logo http:// 400" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\",\"max_sites\":1,\"max_clients\":1,\"disk_mb\":0,\"traffic_gb\":0,\"logo_url\":\"http://x.example.com/a.png\"}" $B/api/v1/resellers)" 400
ok "POST /users ile rol=reseller açılamaz 400" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\",\"role\":\"reseller\"}" $B/api/v1/users)" 400
RAID=$(api -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\",\"max_sites\":1,\"max_clients\":2,\"disk_mb\":0,\"traffic_gb\":0,\"panel_name\":\"Bayi A\"}" $B/api/v1/resellers | J "d['reseller']['id']")
RBID=$(api -X POST -d "{\"username\":\"$RB\",\"password\":\"$PB\",\"max_sites\":1,\"max_clients\":0,\"disk_mb\":0,\"traffic_gb\":0}" $B/api/v1/resellers | J "d['reseller']['id']")
ok "iki bayi oluştu" "$([ -n "$RAID" ] && [ -n "$RBID" ] && echo ok)" ok
ok "aynı kullanıcı adı 409" "$(cd_ $ADM -X POST -d "{\"username\":\"$RA\",\"password\":\"$PA\",\"max_sites\":1,\"max_clients\":1,\"disk_mb\":0,\"traffic_gb\":0}" $B/api/v1/resellers)" 409
ok "yönetici bayi ayrıntısı: kota" "$(api $B/api/v1/resellers/$RAID | J "(d['reseller']['max_sites'],d['reseller']['max_clients'],d['reseller']['panel_name'])")" "(1, 2, 'Bayi A')"
ok "bayi listesinde ikisi de var" "$(api $B/api/v1/resellers | J "len([r for r in d['resellers'] if r['username'] in ('$RA','$RB')])")" 2

echo "=== bayi oturumu ve kendi uçları"
ok "bayi A girişi" "$(login $JA $RA $PA)" 200
ok "bayi B girişi" "$(login $JB $RB $PB)" 200
ok "/me rol reseller + marka" "$(as $JA $B/api/v1/me | J "(d['role'],d['brand']['name'])")" "('reseller', 'Bayi A')"
ok "/reseller kullanım sıfır" "$(as $JA $B/api/v1/reseller | J "(d['usage']['sites'],d['usage']['clients'],d['usage']['full'])")" "(0, 0, [])"
ok "marka: panel_name değişir" "$(as $JA -X PATCH -d '{"panel_name":"Bayi A Host"}' $B/api/v1/reseller | J "d['brand']['name']")" "Bayi A Host"
ok "marka: HTML içeren ad 400" "$(cd_ $JA -X PATCH -d '{"panel_name":"<b>x</b>"}' $B/api/v1/reseller)" 400
ok "marka: http logo 400" "$(cd_ $JA -X PATCH -d '{"logo_url":"http://x.example.com/a.png"}' $B/api/v1/reseller)" 400
ok "marka: javascript: logo 400" "$(cd_ $JA -X PATCH -d '{"logo_url":"javascript:alert(1)"}' $B/api/v1/reseller)" 400
ok "bayi kendi kotasını yükseltemez (bilinmeyen alan 400)" "$(cd_ $JA -X PATCH -d '{"max_sites":99}' $B/api/v1/reseller)" 400
ok "kota değişmedi" "$(api $B/api/v1/resellers/$RAID | J "d['reseller']['max_sites']")" 1

echo "=== bayi yönetici uçlarına giremez (403)"
for p in "GET /users" "GET /tokens" "GET /resellers" "GET /resellers/$RBID" "GET /packages" "GET /firewall" "GET /logins" "GET /audit"; do
  ok "bayi $p" "$(cd_ $JA -X ${p% *} $B/api/v1${p#* })" 403
done
ok "bayi kendini yükseltemez: PATCH /resellers/{kendi}" "$(cd_ $JA -X PATCH -d '{"max_sites":99,"max_clients":99}' $B/api/v1/resellers/$RAID)" 403
ok "bayi başka bayiyi değiştiremez: PATCH /resellers/{B}" "$(cd_ $JA -X PATCH -d '{"max_sites":99}' $B/api/v1/resellers/$RBID)" 403
ok "bayi bayi silemez" "$(cd_ $JA -X DELETE $B/api/v1/resellers/$RBID)" 403
ok "bayi bayi açamaz" "$(cd_ $JA -X POST -d "{\"username\":\"e2ers2x$SFX\",\"password\":\"$PA\",\"max_sites\":1,\"max_clients\":1,\"disk_mb\":0,\"traffic_gb\":0}" $B/api/v1/resellers)" 403
ok "bayi /users ile hesap açamaz" "$(cd_ $JA -X POST -d "{\"username\":\"e2ers2y$SFX\",\"password\":\"$PA\",\"role\":\"admin\"}" $B/api/v1/users)" 403
ok "bayi token üretemez" "$(cd_ $JA -X POST -d '{"name":"e2ers2-t","scope":"full"}' $B/api/v1/tokens)" 403
ok "bayi başka bayinin parolasını değiştiremez" "$(cd_ $JA -X PATCH -d "{\"password\":\"$PA-yeni-1\"}" $B/api/v1/users/$RBID)" 403
ok "bayi B yine girebiliyor (parola değişmedi)" "$(cd_ $JB $B/api/v1/me)" 200

echo "=== müşteri oluşturma ve müşteri kotası (max_clients=2)"
ok "müşteri: kısa parola 400" "$(cd_ $JA -X POST -d "{\"username\":\"$C1\",\"password\":\"kisa\"}" $B/api/v1/reseller/customers)" 400
ok "müşteri: rol alanı kabul edilmez 400" "$(cd_ $JA -X POST -d "{\"username\":\"$C1\",\"password\":\"$PC1\",\"role\":\"admin\"}" $B/api/v1/reseller/customers)" 400
ok "müşteri 1 oluşur (rol client)" "$(as $JA -X POST -d "{\"username\":\"$C1\",\"password\":\"$PC1\",\"email\":\"$C1@example.com\"}" $B/api/v1/reseller/customers | J "(d['username'],d['role'])")" "('$C1', 'client')"
ok "müşteri: aynı ad 409" "$(cd_ $JA -X POST -d "{\"username\":\"$C1\",\"password\":\"$PC1\"}" $B/api/v1/reseller/customers)" 409
ok "müşteri: yönetici adı 409" "$(cd_ $JA -X POST -d "{\"username\":\"admin\",\"password\":\"$PC1\"}" $B/api/v1/reseller/customers)" 409
ok "müşteri: aynı e-posta 409" "$(cd_ $JA -X POST -d "{\"username\":\"$C2\",\"password\":\"$PC2\",\"email\":\"$C1@example.com\"}" $B/api/v1/reseller/customers)" 409
ok "müşteri 2 oluşur" "$(cd_ $JA -X POST -d "{\"username\":\"$C2\",\"password\":\"$PC2\"}" $B/api/v1/reseller/customers)" 201
ok "üçüncü müşteri kota dolu 403" "$(cd_ $JA -X POST -d "{\"username\":\"e2ers2c3$SFX\",\"password\":\"$PC2\"}" $B/api/v1/reseller/customers)" 403
ok "/reseller: clients=2, full=[clients]" "$(as $JA $B/api/v1/reseller | J "(d['usage']['clients'],d['usage']['full'])")" "(2, ['clients'])"
ok "bayi A listesi yalnız kendi 2 müşterisi" "$(as $JA $B/api/v1/reseller/customers | J "sorted(c['username'] for c in d)")" "['$C1', '$C2']"
UC1=$(uid $C1); UC2=$(uid $C2)
ok "yönetici müşteriyi kullanıcı listesinde görür" "$([ -n "$UC1" ] && [ -n "$UC2" ] && echo ok)" ok

echo "=== bayiler arası yalıtım (müşteriler)"
ok "B müşterisi oluşur (sınırsız kota)" "$(cd_ $JB -X POST -d "{\"username\":\"$CB\",\"password\":\"$PCB\"}" $B/api/v1/reseller/customers)" 201
UCB=$(uid $CB)
ok "B listesinde A'nın müşterileri yok" "$(as $JB $B/api/v1/reseller/customers | J "[c['username'] for c in d]")" "['$CB']"
ok "A, B'nin müşterisini değiştiremez (404)" "$(cd_ $JA -X PATCH -d "{\"password\":\"$PA-yeni-2\"}" $B/api/v1/reseller/customers/$UCB)" 404
ok "A, B'nin müşterisini silemez (404)" "$(cd_ $JA -X DELETE $B/api/v1/reseller/customers/$UCB)" 404
ok "A, B'nin müşterisine site atayamaz (404)" "$(cd_ $JA -X PUT -d '{"sites":[]}' $B/api/v1/reseller/customers/$UCB/sites)" 404
ok "var olmayan müşteri aynı yanıt (404)" "$(cd_ $JA -X DELETE $B/api/v1/reseller/customers/99999999)" 404
ok "A, B'nin müşterisini /users üzerinden silemez" "$(cd_ $JA -X DELETE $B/api/v1/users/$UCB)" 403
ok "B müşterisi hâlâ var" "$(uid $CB | grep -c .)" 1
ok "müşteri parolası A tarafından değişmedi (B müşterisi girer)" "$(login $JBC $CB $PCB)" 200

echo "=== müşteri e-posta/parola yönetimi"
ok "müşteri girişi (C1)" "$(login $J1 $C1 $PC1)" 200
ok "C1 /me client" "$(as $J1 $B/api/v1/me | J "d['role']")" client
ok "C1 bayi markasını görür" "$(as $J1 $B/api/v1/me | J "d.get('brand',{}).get('name')")" "Bayi A Host"
ok "boş PATCH 400" "$(cd_ $JA -X PATCH -d '{}' $B/api/v1/reseller/customers/$UC1)" 400
ok "geçersiz e-posta 400" "$(cd_ $JA -X PATCH -d '{"email":"bozuk"}' $B/api/v1/reseller/customers/$UC1)" 400
ok "e-posta değişir" "$(as $JA -X PATCH -d "{\"email\":\"$C1-yeni@example.com\"}" $B/api/v1/reseller/customers/$UC1 | J "d['email']")" "$C1-yeni@example.com"
ok "C2'nin e-postası C1'inkine çakışırsa 409" "$(cd_ $JA -X PATCH -d "{\"email\":\"$C1-yeni@example.com\"}" $B/api/v1/reseller/customers/$UC2)" 409
PC1N=$(pw)
ok "parola sıfırlanır" "$(cd_ $JA -X PATCH -d "{\"password\":\"$PC1N\"}" $B/api/v1/reseller/customers/$UC1)" 200
ok "sıfırlanınca müşteri oturumu kapanır (401)" "$(cd_ $J1 $B/api/v1/me)" 401
ok "yeni parolayla giriş" "$(login $J1 $C1 $PC1N)" 200

echo "=== müşteri bayi/yönetici uçlarına giremez"
for p in "GET /reseller" "GET /reseller/customers" "GET /resellers" "GET /users" "GET /tokens"; do
  ok "müşteri $p" "$(cd_ $J1 -X ${p% *} $B/api/v1$(echo "${p#* }"))" 403
done
ok "müşteri müşteri açamaz" "$(cd_ $J1 -X POST -d "{\"username\":\"e2ers2z$SFX\",\"password\":\"$PC1N\"}" $B/api/v1/reseller/customers)" 403
ok "müşteri site açamaz" "$(cd_ $J1 -X POST -d "{\"domain\":\"e2ers2z-$SFX.localhost\",\"kind\":\"static\"}" $B/api/v1/sites)" 403

echo "=== bayi siteleri: tür kısıtı ve kota (max_sites=1)"
ok "bayi nextjs açamaz 403" "$(cd_ $JA -X POST -d "{\"domain\":\"e2ers2n-$SFX.localhost\",\"kind\":\"nextjs\",\"repo_url\":\"https://github.com/example/x.git\"}" $B/api/v1/sites)" 403
ok "bayi node açamaz 403" "$(cd_ $JA -X POST -d "{\"domain\":\"e2ers2n-$SFX.localhost\",\"kind\":\"node\",\"repo_url\":\"https://github.com/example/x.git\"}" $B/api/v1/sites)" 403
ok "geçersiz alan adı 400" "$(cd_ $JA -X POST -d '{"domain":"bozuk alan","kind":"static"}' $B/api/v1/sites)" 400
ok "alan adı kurulmadı (nextjs reddi)" "$(sid e2ers2n-$SFX.localhost | grep -c .)" 0
ok "A site 1 (static)" "$(cd_ $JA -X POST -d "{\"domain\":\"$DA1\",\"kind\":\"static\"}" $B/api/v1/sites)" 201
ok "A ikinci site kota dolu 403" "$(cd_ $JA -X POST -d "{\"domain\":\"$DA2\",\"kind\":\"static\"}" $B/api/v1/sites)" 403
ok "kota reddi sunucuda site bırakmadı" "$(sid $DA2 | grep -c .)" 0
ok "/reseller: sites=1, full=[sites,clients]" "$(as $JA $B/api/v1/reseller | J "(d['usage']['sites'],sorted(d['usage']['full']))")" "(1, ['clients', 'sites'])"
ok "yönetici kotayı 2'ye çıkarır" "$(api -X PATCH -d '{"max_sites":2}' $B/api/v1/resellers/$RAID | J "d['reseller']['max_sites']")" 2
ok "A site 2 artık açılır" "$(cd_ $JA -X POST -d "{\"domain\":\"$DA2\",\"kind\":\"static\"}" $B/api/v1/sites)" 201
ok "A üçüncü site kota dolu 403" "$(cd_ $JA -X POST -d "{\"domain\":\"$DA3\",\"kind\":\"static\"}" $B/api/v1/sites)" 403
ok "B site 1" "$(cd_ $JB -X POST -d "{\"domain\":\"$DB1\",\"kind\":\"static\"}" $B/api/v1/sites)" 201
SA1=$(sid $DA1); SA2=$(sid $DA2); SB1=$(sid $DB1)
ok "site kimlikleri alındı" "$([ -n "$SA1" ] && [ -n "$SA2" ] && [ -n "$SB1" ] && echo ok)" ok

echo "=== bayiler arası yalıtım (siteler)"
ok "A yalnız kendi sitelerini listeler" "$(as $JA $B/api/v1/sites | J "sorted(x['domain'] for x in d)")" "['$DA1', '$DA2']"
ok "B yalnız kendi sitesini listeler" "$(as $JB $B/api/v1/sites | J "[x['domain'] for x in d]")" "['$DB1']"
ok "A kendi sitesinin uptime ucunu okur" "$(cd_ $JA $B/api/v1/sites/$SA1/uptime)" 200
ok "A, B'nin sitesinin uptime ucunu okuyamaz" "$(cd_ $JA $B/api/v1/sites/$SB1/uptime)" 403
ok "A, B'nin sitesini silemez" "$(cd_ $JA -X DELETE $B/api/v1/sites/$SB1)" 403
ok "A, B'nin sitesini askıya alamaz" "$(cd_ $JA -X POST -d '{}' $B/api/v1/sites/$SB1/suspend)" 403
ok "A, B'nin sitesi için cron ekleyemez" "$(cd_ $JA -X POST -d '{"schedule":"* * * * *","command":"true"}' $B/api/v1/sites/$SB1/cron)" 403
ok "B sitesi duruyor" "$(sid $DB1 | grep -c .)" 1
ok "A kendi sitesini askıya alamaz (yönetici kararı)" "$(cd_ $JA -X POST -d '{}' $B/api/v1/sites/$SA1/suspend)" 403
ok "A kendi sitesini çoğaltamaz" "$(cd_ $JA -X POST -d "{\"domain\":\"e2ers2k-$SFX.localhost\"}" $B/api/v1/sites/$SA1/clone)" 403
ok "A /uptime listesini okur" "$(cd_ $JA $B/api/v1/uptime)" 200
ok "A başkasının sitesini wizard/options'tan değil listeden görmez" "$(as $JA $B/api/v1/ssl | J "'$DB1' in str(d)")" False
ok "A, B'nin müşterisine kendi sitesini atayamaz" "$(cd_ $JA -X PUT -d "{\"sites\":[$SA1]}" $B/api/v1/reseller/customers/$UCB/sites)" 404

echo "=== müşteriye site atama"
ok "yabancı site (B'nin) atanamaz 400" "$(cd_ $JA -X PUT -d "{\"sites\":[$SB1]}" $B/api/v1/reseller/customers/$UC1/sites)" 400
ok "kendi + yabancı karışık 400, hiçbiri uygulanmaz" "$(cd_ $JA -X PUT -d "{\"sites\":[$SA1,$SB1]}" $B/api/v1/reseller/customers/$UC1/sites)" 400
ok "atama uygulanmadı" "$(as $JA $B/api/v1/reseller/customers | J "[c.get('sites',[]) for c in d if c['username']=='$C1'][0]")" "[]"
ok "var olmayan site 400" "$(cd_ $JA -X PUT -d '{"sites":[99999999]}' $B/api/v1/reseller/customers/$UC1/sites)" 400
ok "kendi sitesi atanır" "$(as $JA -X PUT -d "{\"sites\":[$SA1]}" $B/api/v1/reseller/customers/$UC1/sites | J "d['sites']")" "[$SA1]"
ok "C1 yalnız atanan siteyi görür" "$(as $J1 $B/api/v1/sites | J "[x['domain'] for x in d]")" "['$DA1']"
ok "C1 atanmamış site erişimi 403 (A'nın diğer sitesi)" "$(cd_ $J1 $B/api/v1/sites/$SA2/uptime)" 403
ok "C1 başka bayinin sitesi 403" "$(cd_ $J1 $B/api/v1/sites/$SB1/uptime)" 403
ok "C1 atanan sitenin uptime ucu 200" "$(cd_ $J1 $B/api/v1/sites/$SA1/uptime)" 200
ok "C2 hiç site görmez" "$(login $T/c2 $C2 $PC2 >/dev/null; as $T/c2 $B/api/v1/sites | J "len(d)")" 0
ok "atama kaldırılır" "$(as $JA -X PUT -d '{"sites":[]}' $B/api/v1/reseller/customers/$UC1/sites | J "d.get('sites',[])")" "[]"
ok "C1 artık site görmez" "$(as $J1 $B/api/v1/sites | J "len(d)")" 0

echo "=== adına gir (impersonate) sınırları"
ok "bayi müşteriye geçemez (yönetici işi) 403" "$(cd_ $JA -X POST -d '{}' $B/api/v1/users/$UC1/impersonate)" 403
ok "bayi B, A'nın müşterisine geçemez 403" "$(cd_ $JB -X POST -d '{}' $B/api/v1/users/$UC1/impersonate)" 403
ok "bayi impersonate/stop: geçiş yok 400" "$(cd_ $JA -X POST -d '{}' $B/api/v1/impersonate/stop)" 400
cp "$ADM" "$JIMP"
ok "yönetici bayi hesabına geçemez 404" "$(cd_ $JIMP -X POST -d '{}' $B/api/v1/users/$RAID/impersonate)" 404
ok "yönetici bayi müşterisine geçer" "$(as $JIMP -X POST -d '{}' $B/api/v1/users/$UC1/impersonate | J "(d['username'],d['role'])")" "('$C1', 'client')"
ok "geçişte /me müşteri" "$(as $JIMP $B/api/v1/me | J "(d['username'],d.get('impersonating'))")" "('$C1', True)"
ok "geçişteki müşteri bayi ucuna giremez" "$(cd_ $JIMP $B/api/v1/reseller)" 403
ok "geçişteki müşteri kullanıcıları göremez" "$(cd_ $JIMP $B/api/v1/users)" 403
ok "geri dönüş" "$(as $JIMP -X POST -d '{}' $B/api/v1/impersonate/stop | J "(d['username'],d['role'])")" "('admin', 'admin')"

echo "=== denetim kaydı"
AUD=$(api "$B/api/v1/audit?actor=$RA&per_page=500")
has "bayi retleri denetime yazıldı (reseller.denied)" "$AUD" "reseller.denied"
has "müşteri oluşturma kaydı" "$AUD" "reseller.customer.create"
has "kota reddi kaydı" "$AUD" "site.create.failed"

echo "=== silme kuralları"
ok "müşterisi/sitesi olan bayi silinemez (yönetici, /resellers) 409" "$(cd_ $ADM -X DELETE $B/api/v1/resellers/$RAID)" 409
ok "müşterisi/sitesi olan bayi silinemez (yönetici, /users) 409" "$(cd_ $ADM -X DELETE $B/api/v1/users/$RAID)" 409
ok "A, C2'yi siler" "$(cd_ $JA -X DELETE $B/api/v1/reseller/customers/$UC2)" 200
ok "silinen müşteri artık yok" "$(uid $C2 | grep -c .)" 0
ok "müşteri kotası boşaldı: yeni müşteri açılır" "$(cd_ $JA -X POST -d "{\"username\":\"e2ers2c3$SFX\",\"password\":\"$PC2\"}" $B/api/v1/reseller/customers)" 201
ok "A, C1'i ve c3'ü siler" "$(cd_ $JA -X DELETE $B/api/v1/reseller/customers/$UC1)$(cd_ $JA -X DELETE $B/api/v1/reseller/customers/$(uid e2ers2c3$SFX))" 200200
ok "silinen müşterinin oturumu geçersiz" "$(cd_ $J1 $B/api/v1/me)" 401
ok "bayi sitesini siler (kendi)" "$(cd_ $JA -X DELETE "$B/api/v1/sites/$SA2?confirm_domain=$DA2")" 200
ok "site silince kota boşalır" "$(as $JA $B/api/v1/reseller | J "d['usage']['sites']")" 1
ok "B müşterisi A'nın silmelerinden etkilenmedi" "$(cd_ $JBC $B/api/v1/me)" 200
ok "yönetici A'nın son sitesini siler" "$(cd_ $ADM -X DELETE "$B/api/v1/sites/$SA1?confirm_domain=$DA1")" 200
ok "yönetici B'nin sitesini siler" "$(cd_ $ADM -X DELETE "$B/api/v1/sites/$SB1?confirm_domain=$DB1")" 200
ok "B'nin müşterisi silinir" "$(cd_ $JB -X DELETE $B/api/v1/reseller/customers/$UCB)" 200
ok "boş bayi silinir (A)" "$(cd_ $ADM -X DELETE $B/api/v1/resellers/$RAID)" 200
ok "boş bayi /users ile silinir (B)" "$(cd_ $ADM -X DELETE $B/api/v1/users/$RBID)" 200
ok "silinen bayinin oturumu geçersiz" "$(cd_ $JA $B/api/v1/me)" 401
ok "bayi A artık yok" "$(api $B/api/v1/resellers | J "len([r for r in d['resellers'] if r['username'] in ('$RA','$RB')])")" 0

echo "=== temizlik denetimi"
sweep
ok "artık kullanıcı yok" "$(api $B/api/v1/users | J "len([u for u in d if u['username'].startswith('e2ers2')])")" 0
ok "artık site yok" "$(api $B/api/v1/sites | J "len([x for x in d if x['domain'].startswith('e2ers2')])")" 0
echo "=== ÖZET: $((N-FAIL))/$N geçti, $FAIL başarısız"
[ "$FAIL" -eq 0 ] && echo "PASS e2e-reseller2 tamam" || echo "FAIL e2e-reseller2: $FAIL hata"
exit $FAIL

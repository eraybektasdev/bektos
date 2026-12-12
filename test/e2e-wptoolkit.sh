#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). WordPress Toolkit: wordpress.org'da eklenti/tema arama ve kurma (gerçek ağ),
# WordPress kullanıcıları (liste, parola sıfırlama, rol, son yönetici), serialize güvenli arama-değiştirme (önizleme, uygulama, kendi alan adı,
# bozulan siteyi yedekten geri yükleme), güncelleme politikası (tek, toplu, şimdi çalıştır), token kısıtları, denetim kaydı ve gizli bilgi.
# wp.localhost (WordPress) sitesi var sayılır. Çıktı: e2e-wptoolkit.out
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 900 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
code() { curl $CO -s -o /dev/null -w '%{http_code}' -m 900 "$@"; }
codeS() { curl $CO -s -o /dev/null -w '%{http_code}' -m 900 -b cj -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 300)"; fi; }
hasnt() { if [ -n "$3" ] && echo "$2" | grep -q -- "$3"; then FAIL=$((FAIL+1)); echo "FAIL $1: '$3' VAR: $(echo "$2" | head -c 300)"; else PASS=$((PASS+1)); echo "ok   $1"; fi; }
D=wp.localhost
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='$D')")
S=$B/api/v1/sites/$SID; W=$S/wp
PUB=/srv/sites/$D/public; U=$(stat -c %U $PUB)
wp() { runuser -u $U -- env HOME=$(getent passwd $U | cut -d: -f6) wp --path=$PUB --skip-plugins --skip-themes --no-color "$@" 2>&1; }
TOK=$(api -X POST -d '{"name":"e2e-wpk","scope":"full"}' $B/api/v1/tokens | J "d['token']")
TR=$(api -X POST -d '{"name":"e2e-wpk-ro","scope":"read"}' $B/api/v1/tokens | J "d['token']")
cleanup() {
  wp plugin deactivate classic-editor >/dev/null; wp plugin delete classic-editor >/dev/null
  wp theme delete twentytwentytwo >/dev/null; wp user delete 9999 --yes >/dev/null
  wp user list --field=user_login | grep -q '^wpkuser$' && wp user delete wpkuser --yes >/dev/null
  wp option delete wpk_ser >/dev/null; wp option delete bektos_break >/dev/null
  rm -f $PUB/wp-content/mu-plugins/wpk-break.php
  api -X PUT -d '{"enabled":false,"core":"minor","plugins":false,"themes":false}' $W/update-policy >/dev/null
  for i in $(api $B/api/v1/tokens | J "' '.join(str(t['id']) for t in d if t['name'].startswith('e2e-wpk'))"); do api -X DELETE $B/api/v1/tokens/$i >/dev/null; done
}
trap cleanup EXIT
api -X POST -d '{}' $S/resume >/dev/null
echo "site=$SID kullanıcı=$U"

echo "=== eklenti ara (wordpress.org)"
R=$(api "$W/search?type=plugin&q=classic%20editor")
ok "arama sonuç döner" "$(echo "$R" | J "'classic-editor' in [x['slug'] for x in d['items']]")" True
has "arama: ad ve sürüm alanları" "$R" '"version"'
ok "arama: HTML temizlendi" "$(echo "$R" | J "any('<' in x.get('description','') for x in d['items'])")" False
ok "arama: kurulu değil" "$(echo "$R" | J "next(x['installed'] for x in d['items'] if x['slug']=='classic-editor')")" False
ok "arama: kurulu eklenti işaretlenir" "$(api "$W/search?type=plugin&q=akismet" | J "next(x['installed'] for x in d['items'] if x['slug']=='akismet')")" True
T=$(api "$W/search?type=theme&q=twenty%20twenty-two")
ok "tema arama" "$(echo "$T" | J "'twentytwentytwo' in [x['slug'] for x in d['items']]")" True
ok "arama türü geçersiz" "$(codeS "$W/search?type=core&q=abcd")" 400
ok "arama sözcüğü '-' ile başlayamaz" "$(codeS "$W/search?type=plugin&q=--url")" 400
ok "arama sözcüğü boş" "$(codeS "$W/search?type=plugin&q=")" 400
ok "token arayabilir" "$(code -H "Authorization: Bearer $TR" "$W/search?type=plugin&q=editor")" 200

echo "=== eklenti kur"
ok "adres ile kurulum reddedilir" "$(api -X POST -d '{"type":"plugin","slug":"https://evil.example/x.zip"}' $W/install | J "d.get('error') and 'red'")" red
ok "yol ile kurulum reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"type":"plugin","slug":"../x"}' $W/install)" 400
ok "büyük harf reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"type":"plugin","slug":"Classic-Editor"}' $W/install)" 400
ok "tür geçersiz" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"type":"core","slug":"classic-editor"}' $W/install)" 400
E=$(api -X POST -d '{"type":"plugin","slug":"zzzz-no-such-plugin-xyz-1"}' $W/install | J "d.get('error')")
has "olmayan eklenti hata verir" "$E" "."
ok "olmayan eklenti kurulmadı" "$(wp plugin is-installed zzzz-no-such-plugin-xyz-1 && echo var || echo yok)" yok
ok "token kuramaz" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d '{"type":"plugin","slug":"classic-editor"}' $W/install)" 403
ok "salt okunur token kuramaz" "$(code -X POST -H "Authorization: Bearer $TR" -H "$H" -d '{"type":"plugin","slug":"classic-editor"}' $W/install)" 403
I=$(api -X POST -d '{"type":"plugin","slug":"classic-editor","activate":true}' $W/install)
ok "kur ve etkinleştir" "$(echo "$I" | J "d.get('error') or 'ok'")" ok
ok "eklenti etkin" "$(wp plugin get classic-editor --field=status)" active
ok "site hâlâ yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
ok "yeniden kurulum reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"type":"plugin","slug":"classic-editor"}' $W/install)" 400
ok "arama artık kurulu diyor" "$(api "$W/search?type=plugin&q=classic%20editor" | J "next(x['status'] for x in d['items'] if x['slug']=='classic-editor')")" active
echo "--- tema kur (etkinleştirmeden)"
CUR=$(wp theme list --status=active --field=name)
ok "tema kurulur" "$(api -X POST -d '{"type":"theme","slug":"twentytwentytwo"}' $W/install | J "d.get('error') or 'ok'")" ok
ok "tema kurulu" "$(wp theme is-installed twentytwentytwo && echo var || echo yok)" var
ok "etkin tema değişmedi" "$(wp theme list --status=active --field=name)" "$CUR"

echo "=== WordPress kullanıcıları"
echo "kullanıcı oluştur: $(wp user create wpkuser wpk@example.com --role=subscriber --user_pass='Ilk-Parola-123!')"
UL=$(api $W/users)
ok "liste: yönetici var" "$(echo "$UL" | J "'admin' in [u['login'] for u in d['users']]")" True
ok "liste: roller" "$(echo "$UL" | J "'editor' in d['roles'] and 'administrator' in d['roles']")" True
hasnt "liste: parola hash'i yok" "$UL" 'pass'
hasnt "liste: hash öneki yok" "$UL" '\$P\$'
UID2=$(echo "$UL" | J "next(u['id'] for u in d['users'] if u['login']=='wpkuser')")
AID=$(echo "$UL" | J "next(u['id'] for u in d['users'] if u['login']=='admin')")
ok "token listeleyebilir" "$(code -H "Authorization: Bearer $TR" $W/users)" 200
echo "--- parola sıfırla"
ok "onaysız sıfırlama istenir" "$(api -X POST -d '{}' $W/users/$UID2/password | J "'confirm_domain' in d.get('error','')")" True
ok "yanlış alan adı reddedilir" "$(api -X POST -d '{"confirm_domain":"baska.example"}' $W/users/$UID2/password | J "'confirm_domain' in d.get('error','')")" True
ok "token sıfırlayamaz" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d "{\"confirm_domain\":\"$D\"}" $W/users/$UID2/password)" 403
ok "olmayan kullanıcı" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"confirm_domain\":\"$D\"}" $W/users/9999/password)" 400
P=$(api -X POST -d "{\"confirm_domain\":\"$D\"}" $W/users/$UID2/password)
NP=$(echo "$P" | J "d.get('password','')"); has "yeni parola döndü" "$NP" "...."
ok "kullanıcı adı döndü" "$(echo "$P" | J "d.get('login')")" wpkuser
ok "eski parola geçersiz" "$(wp eval "echo wp_check_password('Ilk-Parola-123!', get_user_by('login','wpkuser')->user_pass) ? 'gecerli' : 'gecersiz';")" gecersiz
ok "yeni parola geçerli" "$(printf '%s' "$NP" | wp eval "echo wp_check_password(trim(file_get_contents('php://stdin')), get_user_by('login','wpkuser')->user_pass) ? 'gecerli' : 'gecersiz';")" gecerli
echo "--- rol"
ok "abonelik -> editör (onaysız)" "$(api -X POST -d '{"role":"editor"}' $W/users/$UID2/role | J "d.get('error') or 'ok'")" ok
ok "rol değişti" "$(wp user get wpkuser --field=roles)" editor
ok "geçersiz rol" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"role":"yok-boyle-rol"}' $W/users/$UID2/role)" 400
ok "biçimsiz rol" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"role":"--x"}' $W/users/$UID2/role)" 400
ok "aynı rol reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"role":"editor"}' $W/users/$UID2/role)" 400
ok "yönetici yapmak onay ister" "$(api -X POST -d '{"role":"administrator"}' $W/users/$UID2/role | J "'confirm_domain' in d.get('error','')")" True
ok "onayla yönetici yap" "$(api -X POST -d "{\"role\":\"administrator\",\"confirm_domain\":\"$D\"}" $W/users/$UID2/role | J "d.get('error') or 'ok'")" ok
ok "yönetici oldu" "$(wp user get wpkuser --field=roles)" administrator
ok "token rol değiştiremez" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d '{"role":"author"}' $W/users/$UID2/role)" 403
ok "yöneticilikten alma onay ister" "$(api -X POST -d '{"role":"author"}' $W/users/$UID2/role | J "'confirm_domain' in d.get('error','')")" True
ok "yöneticilikten alındı" "$(api -X POST -d "{\"role\":\"author\",\"confirm_domain\":\"$D\"}" $W/users/$UID2/role | J "d.get('error') or 'ok'")" ok
echo "--- son yönetici korunur"
wp user delete wpkuser --yes >/dev/null
ok "tek yönetici düşürülemez" "$(api -X POST -d "{\"role\":\"editor\",\"confirm_domain\":\"$D\"}" $W/users/$AID/role | J "'yönetici' in d.get('error','') and 'ok' or d.get('error')")" ok
ok "yönetici hâlâ yönetici" "$(wp user get admin --field=roles)" administrator

echo "=== arama-değiştirme (serialize güvenli)"
wp option update wpk_ser '{"url":"https://old.example.com/x","list":["http://old.example.com/a","b"],"n":5}' --format=json >/dev/null
RAW=$(wp db query "SELECT option_value FROM wp_options WHERE option_name='wpk_ser'" --skip-column-names)
has "başlangıç: serialize veri" "$RAW" 'a:3:{'
ok "kısa arama reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"pairs":[{"search":"ab","replace":"cd"}],"dry_run":true}' $W/searchreplace)" 400
ok "boş arama reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"pairs":[{"search":"","replace":"cdef"}],"dry_run":true}' $W/searchreplace)" 400
ok "'-' ile başlayan arama reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"pairs":[{"search":"--all-tables","replace":"cdef"}],"dry_run":true}' $W/searchreplace)" 400
ok "çift yok reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"pairs":[],"dry_run":true}' $W/searchreplace)" 400
ok "kendi alan adı başka adresle değişemez" "$(api -X POST -d "{\"pairs\":[{\"search\":\"https://$D\",\"replace\":\"https://baska.example\"}],\"dry_run\":true}" $W/searchreplace | J "'kendi alan adı' in d.get('error','')")" True
PV=$(api -X POST -d '{"pairs":[{"search":"old.example.com","replace":"new.example.org"}],"precise":true,"dry_run":true}' $W/searchreplace)
ok "önizleme: yerler sayılır" "$(echo "$PV" | J "d['replace']['total']")" 1
ok "önizleme: dry_run işareti" "$(echo "$PV" | J "d['replace']['dry_run']")" True
has "önizleme: wp_options tablosu" "$PV" 'wp_options'
ok "önizleme hiçbir şey değiştirmez" "$(wp option get wpk_ser --format=json | grep -c old.example.com)" 1
ok "token önizleyebilir" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d '{"pairs":[{"search":"old.example.com","replace":"new.example.org"}],"dry_run":true}' $W/searchreplace)" 200
ok "token uygulayamaz" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d "{\"pairs\":[{\"search\":\"old.example.com\",\"replace\":\"new.example.org\"}],\"confirm_domain\":\"$D\"}" $W/searchreplace)" 403
ok "onaysız uygulama istenir" "$(api -X POST -d '{"pairs":[{"search":"old.example.com","replace":"new.example.org"}],"precise":true}' $W/searchreplace | J "'confirm_domain' in d.get('error','')")" True
NB=$(api $S/backups | J "d[0]['name'] if d else ''")
AP=$(api -X POST -d "{\"pairs\":[{\"search\":\"old.example.com\",\"replace\":\"new.example.org\"}],\"precise\":true,\"confirm_domain\":\"$D\"}" $W/searchreplace)
ok "uygulama başarılı" "$(echo "$AP" | J "d.get('error') or 'ok'")" ok
ok "uygulama: değişen sayı" "$(echo "$AP" | J "d['replace']['total']")" 1
ok "uygulama yeni yedek aldı (saklama sınırı nedeniyle sayı değil, en yeni ad)" "$(api $S/backups | J "d[0]['name']!='$NB'")" True
ok "veri değişti (json)" "$(wp option get wpk_ser --format=json | python3 -c "import sys,json;print(json.dumps(json.load(sys.stdin),separators=(',',':')))")" '{"url":"https://new.example.org/x","list":["http://new.example.org/a","b"],"n":5}'
RAW2=$(wp db query "SELECT option_value FROM wp_options WHERE option_name='wpk_ser'" --skip-column-names)
has "serialize uzunlukları doğru (s:26 = https://new.example.org/x)" "$RAW2" 's:25:"https://new.example.org/x"'
has "iç içe dizi uzunluğu doğru" "$RAW2" 's:24:"http://new.example.org/a"'
hasnt "eski adres kalmadı" "$RAW2" 'old.example.com'
ok "site hâlâ yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
ok "tekrar önizleme: değişecek yok" "$(api -X POST -d '{"pairs":[{"search":"old.example.com","replace":"new.example.org"}],"dry_run":true}' $W/searchreplace | J "d['replace']['total']")" 0

echo "=== arama-değiştirme: site bozulursa yedekten geri yüklenir"
mkdir -p $PUB/wp-content/mu-plugins
cat > $PUB/wp-content/mu-plugins/wpk-break.php <<'PHP'
<?php
if (get_option('bektos_break') === 'break-me-now') { echo 'BROKEN'; exit(1); }
PHP
chown -R $U: $PUB/wp-content/mu-plugins
wp option update bektos_break fine-state-ok >/dev/null
BR=$(api -X POST -d "{\"pairs\":[{\"search\":\"fine-state-ok\",\"replace\":\"break-me-now\"}],\"precise\":false,\"confirm_domain\":\"$D\"}" $W/searchreplace)
has "bozan değişiklik hata verir" "$(echo "$BR" | J "d.get('error','')")" "."
has "adımlar geri yüklemeyi anlatır" "$BR" 'steps'
ok "veri yedekten döndü" "$(wp option get bektos_break)" fine-state-ok
ok "site yeniden yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
rm -f $PUB/wp-content/mu-plugins/wpk-break.php

echo "=== güncelleme politikası"
G=$(api $W/update-policy)
ok "ilk durum: kapalı" "$(echo "$G" | J "d['enabled']")" False
has "durum alanları" "$G" '"configured"'
ok "geçersiz çekirdek" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"enabled":true,"core":"hepsi"}' $W/update-policy)" 400
ok "geçersiz saat" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"enabled":true,"core":"minor","hour":24}' $W/update-policy)" 400
ok "açık ama hiçbir şey seçili değil" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"enabled":true,"core":"off","plugins":false,"themes":false}' $W/update-policy)" 400
ok "çekirdek 'tümü' onay ister" "$(api -X PUT -d '{"enabled":true,"core":"all","plugins":true,"themes":true,"hour":3}' $W/update-policy | J "'confirm_domain' in d.get('error','')")" True
ok "token politikayı okur" "$(code -H "Authorization: Bearer $TR" $W/update-policy)" 200
ok "salt okunur token yazamaz" "$(code -X PUT -H "Authorization: Bearer $TR" -H "$H" -d '{"enabled":true,"core":"minor","plugins":true}' $W/update-policy)" 403
PU=$(api -X PUT -d '{"enabled":true,"core":"minor","plugins":true,"themes":false,"freq":"weekly","hour":3,"weekday":2}' $W/update-policy)
ok "küçük sürüm politikası kaydedilir" "$(echo "$PU" | J "d.get('error') or (d['core'],d['freq'],d['hour'],d['weekday'],d['configured'])")" "('minor', 'weekly', 3, 2, True)"
ok "sonraki çalışma var" "$(echo "$PU" | J "bool(d.get('next_run'))")" True
ok "okununca aynı" "$(api $W/update-policy | J "(d['core'],d['plugins'],d['themes'])")" "('minor', True, False)"
echo "--- şimdi çalıştır (yalnız bekleyen güncelleme varsa yedek ve güncelleme)"
RN=$(api -X POST -d '{}' $W/update-policy/run)
ok "çalıştırma hatasız" "$(echo "$RN" | J "d.get('error') or 'ok'")" ok
has "sonuç nothing alanı var" "$RN" 'nothing'
ok "çalıştırdıktan sonra site yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
ok "son durum kaydedildi" "$(api $W/update-policy | J "d['last_status'] in ('ok','nothing')")" True
echo "--- bekleyen eklenti güncellemesi varken çalıştır"
wp plugin install classic-editor --version=1.5 --force >/dev/null
ok "eski sürüm kuruldu" "$(wp plugin get classic-editor --field=version)" 1.5
NB2=$(api $S/backups | J "d[0]['name'] if d else ''")
R2=$(api -X POST -d '{}' $W/update-policy/run)
ok "güncelleme çalıştı" "$(echo "$R2" | J "d.get('error') or 'ok'")" ok
ok "eklenti güncellendi" "$(wp plugin get classic-editor --field=version | grep -qx 1.5 && echo eski || echo yeni)" yeni
ok "güncelleme öncesi yedek alındı" "$(api $S/backups | J "d[0]['name']!='$NB2'")" True
ok "güncelleme sonrası site yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
echo "--- toplu"
BL=$(api $B/api/v1/wp/update-policy)
ok "toplu liste: site var" "$(echo "$BL" | J "'$D' in [r['site']['domain'] for r in d['sites']]")" True
ok "toplu liste: yalnız WordPress" "$(echo "$BL" | J "all(r['site']['kind']=='wordpress' for r in d['sites'])")" True
ok "toplu yazma: çekirdek 'tümü' onay ister" "$(api -X PUT -d "{\"site_ids\":[$SID],\"enabled\":true,\"core\":\"all\"}" $B/api/v1/wp/update-policy | J "'major' in d.get('error','')")" True
ok "toplu yazma: site yok" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{}' $B/api/v1/wp/update-policy)" 400
BP=$(api -X PUT -d "{\"site_ids\":[$SID],\"enabled\":false,\"core\":\"minor\",\"plugins\":true}" $B/api/v1/wp/update-policy)
ok "toplu yazma uygulandı" "$(echo "$BP" | J "d.get('applied')")" "['$D']"
ok "toplu: kapalı" "$(api $W/update-policy | J "d['enabled']")" False
ok "salt okunur token toplu yazamaz" "$(code -X PUT -H "Authorization: Bearer $TR" -H "$H" -d "{\"site_ids\":[$SID],\"enabled\":false,\"core\":\"minor\"}" $B/api/v1/wp/update-policy)" 403

echo "=== askıdaki site"
api -X POST -d '{}' $S/suspend >/dev/null
ok "askıda kurulum reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"type":"plugin","slug":"hello-dolly"}' $W/install)" 400
ok "askıda parola sıfırlama reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"confirm_domain\":\"$D\"}" $W/users/$AID/password)" 400
ok "askıda uygulama reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"pairs\":[{\"search\":\"new.example.org\",\"replace\":\"old.example.com\"}],\"confirm_domain\":\"$D\"}" $W/searchreplace)" 400
ok "askıda önizleme çalışır" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"pairs":[{"search":"new.example.org","replace":"old.example.com"}],"dry_run":true}' $W/searchreplace)" 200
api -X POST -d '{}' $S/resume >/dev/null
ok "geri açılınca site yükleniyor" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200

echo "=== denetim kaydı ve gizli bilgi"
A=$(api "$B/api/v1/audit?q=$D&per_page=200")
for act in wp.install wp.user.password wp.user.role wp.searchreplace wp.policy; do has "denetim: $act" "$A" "\"$act\""; done
has "denetim: toplu politika" "$(api "$B/api/v1/audit?q=wp.policy.bulk&per_page=50")" "wp.policy.bulk"
hasnt "denetimde yeni parola yok" "$A" "$NP"
hasnt "denetimde eski parola yok" "$A" "Ilk-Parola-123"
J2=$(journalctl -u bektos -u bektos-agent --since "-30min" --no-pager 2>/dev/null)
hasnt "günlükte yeni parola yok" "$J2" "$NP"
OA=$(curl $CO -s $B/api/v1/openapi.json 2>/dev/null)
echo "=== sonuç: $PASS geçti, $FAIL başarısız"
[ $FAIL -eq 0 ]

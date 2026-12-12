#!/usr/bin/env bash
# Konteyner içinde. Sihirbaz seçenekleriyle WordPress kurar: sürüm, dil, başlık, özel yönetici ve parola.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "=== seçenekler"; api $B/api/v1/wizard/options | J "(d['php'], d['php_default'], d['wp'][:4], len(d['locales']))"
echo "=== geçersiz seçenek"; api -X POST -d '{"domain":"wz.localhost","kind":"wordpress","admin_email":"a@b.com","wp_version":"6.5 --x"}' $B/api/v1/sites | J "d.get('error')"
WV=$(api $B/api/v1/wizard/options | J "d['wp'][2]")
echo "=== kurulum: WP $WV, en_US, özel yönetici"
R=$(api -X POST -d "{\"domain\":\"wz.localhost\",\"kind\":\"wordpress\",\"admin_email\":\"a@b.com\",\"title\":\"Sihirbaz Blog\",\"admin_user\":\"eray\",\"admin_password\":\"benim-uzun-parolam-1\",\"wp_version\":\"$WV\",\"locale\":\"en_US\"}" $B/api/v1/sites)
echo "$R" | J "d.get('error') or (d['steps'][-3:], d['credentials'])"
P=/srv/sites/wz.localhost/public; U=$(stat -c %U $P)
runuser -u $U -- wp --path=$P core version
runuser -u $U -- wp --path=$P option get blogname
runuser -u $U -- wp --path=$P user list --field=user_login
runuser -u $U -- wp --path=$P eval 'echo get_locale()."\n";'
echo "parola doğru mu: $(runuser -u $U -- wp --path=$P eval 'echo wp_check_password("benim-uzun-parolam-1", get_user_by("login","eray")->user_pass) ? "evet":"hayır";')"
SID=$(echo "$R" | J "d['site']['id']")
echo "=== site ekranı verileri"; api $B/api/v1/sites/$SID/wp | J "(d['core'], len(d['plugins']), len(d['themes']))"
echo "=== temizlik"; api -X DELETE "$B/api/v1/sites/$SID?confirm_domain=$(api $B/api/v1/sites | J "next((x['domain'] for x in d if x['id']==$SID),'')")" | J d

#!/usr/bin/env bash
# Konteyner içinde. Statik site: kur, dosya yönet, yedekle, geri yükle, günlükler, sil.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "=== kur"; R=$(api -X POST -d '{"domain":"st.localhost","kind":"static"}' $B/api/v1/sites); echo "$R" | J "d.get('error') or d['steps']"
SID=$(echo "$R" | J "d['site']['id']"); S=$B/api/v1/sites/$SID
echo "ana sayfa: $(curl -sk --resolve st.localhost:443:127.0.0.1 https://st.localhost/ | grep -o 'Siteniz hazır')"
echo "www yönlendirme: $(curl -sk -o /dev/null -w '%{http_code}' --resolve www.st.localhost:443:127.0.0.1 https://www.st.localhost/)"
echo "=== dosya yöneticisi"
api "$S/files?path=/" | J "[e['name'] for e in d['entries']]"
echo "=== dosya yaz"
api -X PUT -d "{\"path\":\"/merhaba.html\",\"data\":\"$(printf '<h1>merhaba dunya</h1>' | base64)\"}" $S/files/content | J "d.get('error') or 'ok'"
echo "yeni dosya: $(curl -sk --resolve st.localhost:443:127.0.0.1 https://st.localhost/merhaba.html)"
echo "=== yedek / geri yükleme"
api -X POST -d '{}' $S/backups | J "d.get('error') or d['name']"
BK=$(api $S/backups | J "d[0]['name']")
api -X DELETE -d '{}' "$S/files?path=/merhaba.html" | J "d.get('error') or 'silindi'"
echo "silindi mi: $(curl -sk -o /dev/null -w '%{http_code}' --resolve st.localhost:443:127.0.0.1 https://st.localhost/merhaba.html)"
api -X POST -d '{"confirm_domain":"st.localhost"}' $S/backups/$BK/restore | J "d.get('error') or d['steps']"
echo "geri geldi mi: $(curl -sk --resolve st.localhost:443:127.0.0.1 https://st.localhost/merhaba.html)"
echo "=== zararlı yazılım taraması"; api -X POST -d '{}' $S/malware-scan | J "d.get('error') or ('bulgu', len(d['findings']))"
echo "=== sınırlar (statik için yok)"; api $S/limits | J "d.get('error')"
echo "=== günlükler"; api $S/logs/site | J "(d['access_enabled'], len(d['access']))"
echo "=== sil"; api -X DELETE "$S?confirm_domain=st.localhost" | J d; ls /srv/sites | tr '\n' ' '; echo; id $(echo st) 2>&1 | head -1 >/dev/null

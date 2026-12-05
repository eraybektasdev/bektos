#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1, 2FA kapalı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
P=/srv/sites/wp.localhost/public; ID=$(stat -c %U $P)
wpc() { runuser -u "$ID" -- wp --path=$P --skip-plugins --skip-themes "$@"; }
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
S=$B/api/v1/sites/1
show() { api $S/db | python3 -c 'import sys,json;d=json.load(sys.stdin);print({k:d[k] for k in ("size_kb","revisions","spam_comments","trash_comments","transients","autoload_kb")},"tablo:",len(d["tables"]),"ilk:",d["tables"][0]["name"])'; }

echo "--- hazirlik: yazi + 5 revizyon, 3 spam, 2 cop yorum, suresi dolmus transient"
PID=$(wpc post create --post_title="Koru beni" --post_content=v0 --post_status=publish --porcelain)
for i in 1 2 3 4 5; do wpc post update $PID --post_content="v$i" >/dev/null; done
for i in 1 2 3; do wpc comment create --comment_post_ID=$PID --comment_content="spam $i" --comment_approved=spam >/dev/null; done
for i in 1 2; do wpc comment create --comment_post_ID=$PID --comment_content="cop $i" --comment_approved=trash >/dev/null; done
wpc comment create --comment_post_ID=$PID --comment_content="gercek yorum" --comment_approved=1 >/dev/null
wpc transient set eski 1 1 >/dev/null; sleep 2
echo "--- bilgi (oncesi)"; show
BK0=$(ls /var/backups/bektos/wp.localhost | wc -l)
for op in revisions spam trash transients optimize; do printf "%s -> " $op; api -X POST -d "{\"op\":\"$op\"}" $S/db/clean | head -c 300; echo; done
echo "--- bilgi (sonrasi)"; show
echo "yazi duruyor mu: $(wpc post get $PID --field=post_title)   gercek yorum: $(wpc comment list --status=approve --format=count)"
echo "yeni yedek sayisi: $(( $(ls /var/backups/bektos/wp.localhost | wc -l) - BK0 )) (revisions+spam+trash icin 3 beklenir; en fazla 7 tutulur)"
echo "--- gecersiz islemler"
for op in drop info 'DROP TABLE wp_posts'; do printf "%s -> " "$op"; api -X POST -d "{\"op\":\"$op\"}" $S/db/clean; echo; done
echo "--- denetim"; api $B/api/v1/audit | python3 -c 'import sys,json;[print(e["action"],e["detail"]) for e in json.load(sys.stdin)[:6]]'

#!/usr/bin/env bash
# Çıkış ölçüm kipini GERÇEK iş yüküyle çalıştırır ve rapor basar (geçti/kaldı değil, ölçüm). Kök olarak, panel kurulu ve yönetici
# hesabı oluşturulmuş sunucuda; PANEL_PASSWORD verilir. WordPress (+Redis önbelleği, cron görevi), Node (heroku örneği) ve statik site kurar.
# Amaç: docs/egress-plan.md açık sorularını ölçmek (kiracılar arası yerel port, loopback ihtiyaçları, özel ağ, e-posta).
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
sid() { api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$1'),0)"; }
sleep_() { python3 -c "import time;time.sleep($1)"; }
WP=wp.localhost; APP=app.localhost; ST=st.localhost

echo "=== 1) ölçüm açılır, siteler kurulur"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":[],"egress_log":true}' $B/api/v1/firewall | J "d.get('error') or ('ölçüm', d['config']['egress_log'])"
api -X POST -d "{\"domain\":\"$WP\",\"kind\":\"wordpress\",\"admin_email\":\"t@example.com\"}" $B/api/v1/sites | head -c 120; echo
api -X POST -d "{\"domain\":\"$ST\",\"kind\":\"static\"}" $B/api/v1/sites | head -c 120; echo
api -X POST -d "{\"domain\":\"$APP\",\"kind\":\"node\",\"repo_url\":\"https://github.com/heroku/node-js-getting-started\",\"branch\":\"main\"}" $B/api/v1/sites | head -c 200; echo
WPID=$(sid $WP); APPID=$(sid $APP); STID=$(sid $ST)
echo "site id'leri: wp=$WPID app=$APPID st=$STID"
echo "=== 2) Redis nesne önbelleği (WordPress)"
api -X POST -d '{}' $B/api/v1/sites/$WPID/cache | J "d.get('error') or (d['enabled'],d['connected'])"
echo "=== 3) cron görevi (sandbox içinde, her dakika)"
python3 -c "import json;print(json.dumps({'schedule':'* * * * *','label':'wpcron','command':'wp cron event run --due-now --path=/srv/sites/$WP/public'}))" | api -X POST -d @- $B/api/v1/sites/$WPID/cron | head -c 100; echo
# sayaçlar sıfırlanır: kurulum trafiği ayrı raporlanır
echo "=== 4) kurulum sırasındaki ölçüm (sayaçlar)"
api $B/api/v1/firewall | J "d.get('egress_counts')"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":[],"egress_log":true}' $B/api/v1/firewall >/dev/null   # sayaçları sıfırla
WPU=$(stat -c %U /srv/sites/$WP/public); APPU=$(stat -c %U /srv/sites/$APP); STU=$(stat -c %U /srv/sites/$ST)
date +%s > /tmp/egr-workload-start

echo "=== 5) iş yükü (yaklaşık 4 dakika)"
R="--resolve $WP:443:127.0.0.1 --resolve $APP:443:127.0.0.1 --resolve $ST:443:127.0.0.1 -sk -o /dev/null -w %{http_code}"
for round in $(seq 1 12); do
  for d in $WP $APP $ST; do curl $R https://$d/ >/dev/null; sleep_ 0.4; done
  curl $R "https://$WP/wp-login.php" >/dev/null; curl $R "https://$WP/wp-json/" >/dev/null; curl $R "https://$WP/?s=test" >/dev/null
  curl $R "https://$WP/wp-cron.php?doing_wp_cron" >/dev/null
  if [ $round -eq 2 ]; then
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public core check-update >/dev/null 2>&1
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public plugin list >/dev/null 2>&1
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public eval 'echo wp_remote_retrieve_response_code(wp_remote_get(home_url("/"), ["sslverify"=>false]));' >/dev/null 2>&1   # sitenin kendine istekleri (Site Health, zamanlayıcı)
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public eval 'echo wp_remote_retrieve_response_code(wp_remote_get(rest_url(), ["sslverify"=>false]));' >/dev/null 2>&1
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public redis status >/dev/null 2>&1
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public plugin install hello-dolly >/dev/null 2>&1
  fi
  if [ $round -eq 4 ]; then
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public eval 'wp_mail("a@example.com","t","t");' >/dev/null 2>&1   # yerel posta yolu
    runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public theme update --all >/dev/null 2>&1
  fi
  sleep_ 15
done

echo "=== 6) RAPOR"
echo "--- sayaçlar (iş yükü başladığından beri)"
api $B/api/v1/firewall | J "d.get('egress_counts')"
python3 - <<'PY'
import os,re,subprocess,collections
uids={}
for d in os.listdir('/srv/sites'):
    try: uids[os.stat('/srv/sites/'+d).st_uid]=d
    except OSError: pass
start=open('/tmp/egr-workload-start').read().strip()
out=subprocess.run(['journalctl','-k','--no-pager','--since','@'+start,'-o','cat'],capture_output=True,text=True).stdout
c=collections.Counter()
for ln in out.splitlines():
    m=re.search(r'bektos-egress (\w+):',ln)
    if not m: continue
    g=lambda k:(re.search(k+r'=(\S+)',ln) or [0,'-'])[1]
    uid=g('UID'); c[(m.group(1),uids.get(int(uid),uid) if uid.isdigit() else uid,g('PROTO'),g('DST'),g('DPT'))]+=1
print('--- günlük satırları (sınıf, site, proto, hedef, port): sayı  [saniyede 10 sınırı nedeniyle alt sınır]')
for k,v in sorted(c.items(),key=lambda x:(x[0][0],-x[1])): print('%5d  %s'%(v,' '.join(k)))
PY
echo "--- kuruldu mu"
echo "wp: $(curl $R https://$WP/) app: $(curl $R https://$APP/) st: $(curl $R https://$ST/)"
echo "cron kayıtları: $(wc -c < /srv/sites/$WP/cron.log 2>/dev/null) bayt"
echo "=== BİTTİ"

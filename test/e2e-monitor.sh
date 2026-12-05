#!/usr/bin/env bash
# Konteyner içinde. Panelin ölçümlerini df/free/du ile karşılaştırır.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "--- yuk uretiliyor (60 sn, 1 cekirdek) ve ikinci olcum bekleniyor"
( timeout 62 sh -c 'while :; do :; done' ) & 
sleep 70
echo "=== 1) sistem olculeri"
M=$(api "$B/api/v1/system/metrics?hours=1"); echo "$M" | J "len(d['samples']),'ornek; uyarilar:',d['alerts']"
echo "$M" | J "'panel: cpu=%.0f%% bellek=%d MB / %d MB disk=%.1f GB / %.1f GB load1=%.2f' % (d['latest']['cpu'], d['latest']['mem_used']/1048576, d['latest']['mem_total']/1048576, d['latest']['disk_used']/2**30, d['latest']['disk_total']/2**30, d['latest']['load1'])"
free -m | awk '/Mem:/{printf "free : toplam=%d MB kullanilabilir=%d MB\n",$2,$7}'; df -B1G / | awk 'NR==2{printf "df   : %s GB / %s GB\n",$3,$2}'; cat /proc/loadavg | awk '{print "load : "$1}'
echo "--- cekirdek sayisi: $(nproc) (1 cekirdek dolu yuk beklenir: cpu ~%50 / 2 cekirdek)"
echo "=== 2) kimlik dogrulama / aralik sinirlari"
curl $CO -s -o /dev/null -w "%{http_code}\n" $B/api/v1/system/metrics
api "$B/api/v1/system/metrics?hours=99999" | J "d['hours']"
echo "=== 3) site kullanimi (du ile karsilastir)"
api "$B/api/v1/system/usage?fresh=1" | J "[(x['domain'],x['disk_kb'],x['backup_kb'],x['rss_kb'],x['procs']) for x in d['sites']]"
for d in /srv/sites/*; do printf "du %s: %s KB  yedek: %s KB\n" "$(basename $d)" "$(du -sk -x $d | cut -f1)" "$(du -sk -x /var/backups/bektos/$(basename $d) 2>/dev/null | cut -f1)"; done
echo "=== 4) onbellek: ikinci cagri ayni zaman damgasi"
A=$(api "$B/api/v1/system/usage" | J "d['at']"); sleep 2; Bt=$(api "$B/api/v1/system/usage" | J "d['at']"); [ "$A" = "$Bt" ] && echo "onbellekten geldi" || echo "ONBELLEK YOK"
echo "=== 5) token ile okuma"
TR=$(api -X POST -d '{"name":"e2e-mon","scope":"read"}' $B/api/v1/tokens | J "d['token']")
curl $CO -s -H "Authorization: Bearer $TR" "$B/api/v1/system/metrics?hours=1" | J "len(d['samples'])"

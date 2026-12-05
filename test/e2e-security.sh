#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1, app.localhost = Node sitesi).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 300 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
W="curl -sk --resolve wp.localhost:443:127.0.0.1 -o /dev/null -w %{http_code}"
echo "=== 1) filtre kapaliyken: normal=$($W https://wp.localhost/) saldiri=$($W 'https://wp.localhost/?q=../../etc/passwd')"
echo "=== 2) filtreyi ac"
api -X POST -d '{"enabled":true}' $B/api/v1/security/waf | J "d.get('error') or (d['waf'],d['steps'])"
grep -c bektos_waf /etc/caddy/sites/*.caddy | head
echo "normal:   $($W https://wp.localhost/)"
echo "wp-admin: $($W https://wp.localhost/wp-login.php)"
echo "traversal:$($W 'https://wp.localhost/?q=../../etc/passwd')"
echo "union:    $($W 'https://wp.localhost/?id=1%20union%20select%201,2')"
echo "script:   $($W 'https://wp.localhost/?s=%3Cscript%3Ealert(1)')"
echo "sqlmap UA:$(curl -sk --resolve wp.localhost:443:127.0.0.1 -A 'sqlmap/1.7' -o /dev/null -w %{http_code} https://wp.localhost/)"
echo "tarayici: $(curl -sk --resolve wp.localhost:443:127.0.0.1 -A 'Mozilla/5.0 Firefox' -o /dev/null -w %{http_code} https://wp.localhost/)"
echo "=== 3) yeni site de filtreyi alir mi (app.localhost vhost)"; grep -c "import bektos_waf" /etc/caddy/sites/app.localhost.caddy
echo "=== 4) zararli dosyalar yerlestir ve tara"
P=/srv/sites/wp.localhost/public
U=$(stat -c %U $P)
printf '<?php\n// tema\n@eval(base64_decode($_POST["x"]));\n' > $P/wp-content/themes/z.php
printf '<?php system($_GET["cmd"]); ?>\n' > $P/wp-content/uploads/shell.php
printf '<div style="display:none"><a href="http://spam.example">viagra</a></div>\n<?php ?>' > $P/wp-content/themes/h.php
cp $P/wp-includes/version.php /tmp/version.php.orig; sed -i 's/^\/\/ .*/\/\/ degistirildi/;1a \/\/ tampered' $P/wp-includes/version.php
chown $U:$U $P/wp-content/themes/z.php $P/wp-content/uploads/shell.php $P/wp-content/themes/h.php
api -X POST -d '{}' $B/api/v1/sites/$ID/malware-scan | J "d.get('error') or ([(f['rule'],f['file'],f['severity']) for f in d['findings']], 'core:', d['core_checked'], d['core_modified'], 'clam:', d['clamav'])"
echo "=== 5) karantina: gecersiz yol reddedilmeli, gercek dosya tasinmali"
api -X POST -d '{"path":"../../../etc/passwd"}' $B/api/v1/sites/$ID/quarantine; echo
ln -sf /etc/passwd $P/wp-content/uploads/link.php
api -X POST -d '{"path":"wp-content/uploads/link.php"}' $B/api/v1/sites/$ID/quarantine; echo
api -X POST -d '{"path":"wp-content/uploads/shell.php"}' $B/api/v1/sites/$ID/quarantine | J "d.get('error') or d['steps']"
ls $P/wp-content/uploads/shell.php 2>&1 | head -1; ls -l /var/backups/bektos/wp.localhost/quarantine/
cp /tmp/version.php.orig $P/wp-includes/version.php; chown $U:$U $P/wp-includes/version.php; rm -f $P/wp-content/uploads/link.php $P/wp-content/themes/z.php $P/wp-content/themes/h.php
echo "=== 6) token: tarama olur, karantina/filtre olmaz"
TOK=$(api -X POST -d '{"name":"e2e-sec","scope":"read"}' $B/api/v1/tokens | J "d['token']")
curl $CO -s -m 120 -H "Authorization: Bearer $TOK" -H "$H" -X POST -d '{}' $B/api/v1/sites/$ID/malware-scan | cut -c1-60; echo
curl $CO -s -H "Authorization: Bearer $TOK" -H "$H" -X POST -d '{"enabled":false}' $B/api/v1/security/waf; echo
echo "=== 7) filtreyi kapat"
api -X POST -d '{"enabled":false}' $B/api/v1/security/waf | J "d.get('error') or (d['waf'],d['steps'])"
grep -c bektos_waf /etc/caddy/sites/*.caddy | head -3
echo "saldiri artik: $($W 'https://wp.localhost/?q=../../etc/passwd')"

#!/usr/bin/env bash
# Konteyner içinde çalışır. Gerçek wp-cli taraması; zafiyet verisi yerel bir test dosyasından gelir
# (Wordfence'in gerçek biçimi bu betikle doğrulanmaz).
set -u
cd /tmp
H='Content-Type: application/json'
ID=$(stat -c %U /srv/sites/wp.localhost/public)

# 1) temiz tarama (zafiyet verisi yok)
curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' localhost:8443/api/v1/login >/dev/null
echo "--- tarama 1 (veritabanı yok, temiz site)"
curl -s -m 120 -b cj -X POST -H "$H" -d '{}' localhost:8443/api/v1/sites/1/scan | python3 -m json.tool 2>/dev/null | head -40 || true

# 2) web shell + değiştirilmiş çekirdek dosyası ekle
runuser -u "$ID" -- mkdir -p /srv/sites/wp.localhost/public/wp-content/uploads/2026
runuser -u "$ID" -- sh -c "echo '<?php echo 1;' > /srv/sites/wp.localhost/public/wp-content/uploads/2026/shell.php"
runuser -u "$ID" -- sh -c "echo '// tampered' >> /srv/sites/wp.localhost/public/wp-includes/version.php"

# 3) test zafiyet verisi
cat > /var/lib/bektos/vuln-feed.json <<'JSON'
{"t1":{"id":"t1","title":"Test: Hello Dolly zafiyeti","cve":"CVE-TEST-1","cvss":{"score":9.1,"rating":"Critical"},
 "software":[{"type":"plugin","slug":"hello","affected_versions":{"x":{"from_version":"*","from_inclusive":true,"to_version":"99","to_inclusive":true}},"patched_versions":["100"]}]}}
JSON
chown bektos:bektos /var/lib/bektos/vuln-feed.json
systemctl restart bektos; sleep 1
curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' localhost:8443/api/v1/login >/dev/null
echo "--- vuln durumu"
curl -s -b cj localhost:8443/api/v1/vuln; echo
echo "--- tarama 2 (zafiyet + shell + değişen çekirdek)"
curl -s -m 120 -b cj -X POST -H "$H" -d '{}' localhost:8443/api/v1/sites/1/scan | python3 -m json.tool 2>/dev/null || curl -s -m 120 -b cj -X POST -H "$H" -d '{}' localhost:8443/api/v1/sites/1/scan
echo
echo "--- son rapor kayıtlı mı"
curl -s -b cj localhost:8443/api/v1/sites/1/scan | head -c 120; echo

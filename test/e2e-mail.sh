#!/usr/bin/env bash
# Konteyner içinde (internet erişimi var; paketleri kurar). Caddy'nin yerel CA'sı sertifika verir.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "=== 1) kurulumdan once"; api $B/api/v1/mail | J "(d['installed'],d['ready'])"
echo "=== 2) kurulum (paketler iner, birkac dakika surebilir)"
api -X POST -d '{"hostname":"mail.localhost"}' $B/api/v1/mail/setup | J "d.get('error') or (d['ready'],d['tls'],d['steps'])"
systemctl is-active postfix dovecot opendkim
echo "=== 3) alan adi + kutular"
api -X POST -d '{"domain":"ornek.test"}' $B/api/v1/mail/domains | J "d.get('error') or [(r['type'],r['name']) for r in d['domains'][0]['records']]"
api -X POST -d '{"domain":"ornek.test","local":"ali","password":"uzun-bir-parola-123"}' $B/api/v1/mail/boxes | J "d.get('error') or d['domains'][0]['boxes']"
api -X POST -d '{"domain":"ornek.test","local":"veli","password":"baska-parola-4567"}' $B/api/v1/mail/boxes >/dev/null
api -X POST -d '{"domain":"ornek.test","local":"info","dest":"veli@ornek.test"}' $B/api/v1/mail/aliases | J "d.get('error') or d['domains'][0]['aliases']"
echo "=== 4) giden posta: 587 + STARTTLS + kimlik dogrulama (ali -> info takma adi -> veli)"
python3 - <<'PY'
import smtplib, ssl, imaplib, time, email
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
s = smtplib.SMTP("127.0.0.1", 587, timeout=30); s.starttls(context=ctx)
try:
    s.login("ali@ornek.test", "yanlis-parola-123"); print("YANLIS PAROLA KABUL EDILDI")
except smtplib.SMTPAuthenticationError: print("yanlis parola reddedildi")
s.login("ali@ornek.test", "uzun-bir-parola-123")
s.sendmail("ali@ornek.test", ["info@ornek.test"], "From: ali@ornek.test\r\nTo: info@ornek.test\r\nSubject: merhaba\r\n\r\nbektOS e2e\r\n"); s.quit()
print("gonderildi")
# kimlik dogrulamasiz relay reddedilmeli (25)
import socket
try: ip = socket.gethostbyname(socket.gethostname())
except OSError: ip = "127.0.0.1"  # RHEL: makine adı /etc/hosts içinde olmayabilir
if ip.startswith("127."): ip = [l.split()[3].split("/")[0] for l in __import__("subprocess").check_output(["ip","-4","-o","addr","show","scope","global"]).decode().splitlines()][0]
print("dis arayuz:", ip)
s = smtplib.SMTP(ip, 25, timeout=30)
try:
    s.sendmail("x@disari.test", ["biri@baska-alan.example"], "Subject: x\r\n\r\nx\r\n"); print("ACIK RELAY!")
except smtplib.SMTPRecipientsRefused: print("acik relay yok")
s.quit()
time.sleep(4)
m = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx)
m.login("veli@ornek.test", "baska-parola-4567"); m.select("INBOX")
typ, data = m.search(None, "ALL"); ids = data[0].split(); print("veli gelen kutusu:", len(ids))
if ids:
    msg = email.message_from_bytes(m.fetch(ids[0], "(RFC822)")[1][0][1])
    print("konu:", msg["Subject"], "| DKIM imzasi:", "var" if msg["DKIM-Signature"] else "YOK")
try:
    m2 = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx); m2.login("veli@ornek.test", "yanlis-parola-123"); print("YANLIS PAROLA KABUL")
except imaplib.IMAP4.error: print("imap yanlis parola reddedildi")
PY
echo "=== 5) kok kullanicisi IMAP'e girememeli"
python3 - <<'PY'
import imaplib, ssl
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
try:
    imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx).login("root", "x"); print("ROOT GIRDI")
except imaplib.IMAP4.error: print("sistem kullanicisi giremez")
PY
ls -la /var/vmail/ornek.test/ 2>&1 | head -5
echo "=== 6) kutu sil / alan sil"
api -X DELETE $B/api/v1/mail/boxes/ornek.test/ali | J "d.get('error') or len(d['domains'][0]['boxes'])"
api -X DELETE $B/api/v1/mail/domains/ornek.test | J "d.get('error') or len(d['domains'])"
ls /var/vmail

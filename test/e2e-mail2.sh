#!/usr/bin/env bash
# Konteyner içinde (root). E-posta ikinci grup: kota, kullanım, yönlendirme, otomatik yanıt, parola sıfırlama, gönderici (From)
# kısıtı, DKIM anahtarı/kaydı, DNS denetimi, yakalama-hepsi takma adı, yetki. test/e2e-mail.sh'nin kapsadığı (kurulum, temel
# kutu/takma ad, açık relay, IMAP) şeyleri tekrarlamaz. Posta kurulu değilse kurar (internet gerekir). Port 25'i postfix tutabilir;
# bu betik yalnız 587 (STARTTLS) ve 993 (IMAPS) kullanır. Çıktıda "FAIL" ile başlayan satır = başarısız.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
pass=0; fail=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: beklenen '$3', gelen '$2'"; fail=$((fail+1)); fi; }
# hata bekleyen çağrı: yanıtta "error" alanı var mı
err() { J "'error' in d" 2>/dev/null || echo yanit-yok; }

D=e2em2-$$.test            # benzersiz, geçici posta alan adı
D2=e2em2b-$$.test
PA=$(head -c12 /dev/urandom | od -An -tx1 | tr -d ' \n')-Aa1   # rastgele parolalar; betik bitince hiçbir yerde kalmaz
PB=$(head -c12 /dev/urandom | od -An -tx1 | tr -d ' \n')-Bb2
export D D2 PA PB
clean() { api -X DELETE $B/api/v1/mail/domains/$D >/dev/null 2>&1; api -X DELETE $B/api/v1/mail/domains/$D2 >/dev/null 2>&1; rm -f /tmp/e2em2.py /tmp/e2em2.out /tmp/cj; }
trap clean EXIT
# önceki yarım kalmış çalıştırmaların artıkları (aynı önek)
for old in $(api $B/api/v1/mail | J "' '.join(x['name'] for x in d['domains'] if x['name'].startswith('e2em2'))" 2>/dev/null); do api -X DELETE $B/api/v1/mail/domains/$old >/dev/null; done
dom() { J "next(x for x in d['domains'] if x['name']=='$D')$1"; }

echo "=== 0) kurulum durumu"
READY=$(api $B/api/v1/mail | J "d['ready']")
if [ "$READY" != "True" ]; then
  echo "posta kurulu değil, kuruluyor"
  api -X POST -d '{"hostname":"mail.localhost"}' $B/api/v1/mail/setup | J "d.get('error') or d['ready']"
fi
ok "posta hazır" "$(api $B/api/v1/mail | J "d['ready']")" True
SIEVE=$(api $B/api/v1/mail | J "d['sieve']"); QUOTA=$(api $B/api/v1/mail | J "d['quota']")
echo "bilgi: sieve=$SIEVE kota-eklentisi=$QUOTA"

echo "=== 1) yetki: oturumsuz istekler reddedilir"
for p in "GET /mail" "GET /mail/usage" "GET /mail/check/$D" "PUT /mail/forwards" "PUT /mail/autoresponders" "POST /mail/boxes/reset" "PUT /mail/boxes/quota"; do
  c=$(curl $CO -s -o /dev/null -w '%{http_code}' -X ${p% *} -H "$H" -H 'X-Requested-With: x' -d '{}' $B/api/v1${p#* })
  ok "oturumsuz ${p}" "$c" 401
done

echo "=== 2) alan adı: DKIM anahtarı ve kayıtları"
api -X POST -d "{\"domain\":\"$D\"}" $B/api/v1/mail/domains >/dev/null
ok "DKIM TXT kaydı listede" "$(api $B/api/v1/mail | dom "['records']" | python3 -c "import sys,ast;r=ast.literal_eval(sys.stdin.read());print(any(x['type']=='TXT' and x['name']=='bektos._domainkey.$D' and 'v=DKIM1' in x['content'] for x in r))")" True
ok "SPF ve DMARC kaydı var" "$(api $B/api/v1/mail | dom "['records']" | python3 -c "import sys,ast;r=ast.literal_eval(sys.stdin.read());print(any('v=spf1' in x['content'] for x in r) and any('v=DMARC1' in x['content'] for x in r))")" True
ok "MX kaydı var" "$(api $B/api/v1/mail | dom "['records']" | python3 -c "import sys,ast;r=ast.literal_eval(sys.stdin.read());print(any(x['type']=='MX' for x in r))")" True
K=/etc/opendkim/keys/$D/bektos.private
ok "DKIM özel anahtarı var, izin 600" "$(stat -c '%a %U' $K 2>/dev/null)" "600 opendkim"
ok "aynı alan adı ikinci kez eklenemez" "$(api -X POST -d "{\"domain\":\"$D\"}" $B/api/v1/mail/domains | err)" True
ok "geçersiz alan adı reddedilir" "$(api -X POST -d '{"domain":"../etc"}' $B/api/v1/mail/domains | err)" True
api -X POST -d "{\"domain\":\"$D2\"}" $B/api/v1/mail/domains >/dev/null

echo "=== 3) kutular + kota"
ok "kota ile kutu açılır" "$(api -X POST -d "{\"domain\":\"$D\",\"local\":\"ali\",\"password\":\"$PA\",\"quota_mb\":50}" $B/api/v1/mail/boxes | dom "['boxes'][0]['quota_mb']")" 50
api -X POST -d "{\"domain\":\"$D\",\"local\":\"veli\",\"password\":\"$PB\"}" $B/api/v1/mail/boxes >/dev/null
api -X POST -d "{\"domain\":\"$D2\",\"local\":\"zeki\",\"password\":\"$PB\"}" $B/api/v1/mail/boxes >/dev/null
ok "kota değiştirilir (PUT)" "$(api -X PUT -d "{\"domain\":\"$D\",\"local\":\"veli\",\"quota_mb\":20}" $B/api/v1/mail/boxes/quota | dom "['boxes'][[b['address'] for b in next(x for x in d['domains'] if x['name']=='$D')['boxes']].index('veli@$D')]['quota_mb']")" 20
ok "kota 0 = sınırsız" "$(api -X PUT -d "{\"domain\":\"$D\",\"local\":\"veli\",\"quota_mb\":0}" $B/api/v1/mail/boxes/quota | dom "['boxes'][1]['quota_mb']")" 0
ok "negatif kota reddedilir" "$(api -X PUT -d "{\"domain\":\"$D\",\"local\":\"veli\",\"quota_mb\":-5}" $B/api/v1/mail/boxes/quota | err)" True
ok "aşırı büyük kota reddedilir" "$(api -X PUT -d "{\"domain\":\"$D\",\"local\":\"veli\",\"quota_mb\":99999999}" $B/api/v1/mail/boxes/quota | err)" True
ok "olmayan kutuya kota reddedilir" "$(api -X PUT -d "{\"domain\":\"$D\",\"local\":\"yok\",\"quota_mb\":5}" $B/api/v1/mail/boxes/quota | err)" True
[ "$QUOTA" = "True" ] && ok "Dovecot kota yapılandırması (ali 50M)" "$(grep -c 'ali@'$D'.*quota_rule=\*:storage=50M\|ali@'$D'.*50M' /etc/dovecot/bektos-users)" 1

echo "=== 4) gönderici (From) kısıtı + takma ad sahipliği (587)"
api -X POST -d "{\"domain\":\"$D\",\"local\":\"info\",\"dest\":\"ali@$D\"}" $B/api/v1/mail/aliases >/dev/null
ok "takma ad hedefi kaydedildi" "$(api $B/api/v1/mail | dom "['aliases'][0]['dest']")" "ali@$D"
cat > /tmp/e2em2.py <<'PY'
import smtplib, ssl, os
D, D2, PA, PB = os.environ["D"], os.environ["D2"], os.environ["PA"], os.environ["PB"]
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
def send(login, pw, frm, to):
    s = smtplib.SMTP("127.0.0.1", 587, timeout=30); s.starttls(context=ctx); s.login(login, pw)
    try:
        s.sendmail(frm, [to], "From: %s\r\nTo: %s\r\nSubject: e2em2 %s\r\n\r\nx\r\n" % (frm, to, frm)); r = "kabul"
    except smtplib.SMTPSenderRefused: r = "red"
    except smtplib.SMTPRecipientsRefused as e:
        # smtpd_delay_reject (varsayılan evet): reject_sender_login_mismatch RCPT TO'da, "not owned by user" ile döner
        r = "red" if "not owned by user" in str(e) else "alici-red"
    except Exception as e: r = "hata-%s" % type(e).__name__
    try: s.quit()
    except Exception: pass
    return r
print("kendi", send("ali@"+D, PA, "ali@"+D, "veli@"+D))
print("baskasi", send("ali@"+D, PA, "veli@"+D, "veli@"+D))
print("takmaad-sahibi", send("ali@"+D, PA, "info@"+D, "veli@"+D))
print("takmaad-yabanci", send("veli@"+D, PB, "info@"+D, "ali@"+D))
print("baska-alan", send("ali@"+D, PA, "zeki@"+D2, "veli@"+D))
print("uydurma", send("ali@"+D, PA, "yok@"+D, "veli@"+D))
PY
python3 /tmp/e2em2.py > /tmp/e2em2.out 2>&1
cat /tmp/e2em2.out
g() { grep "^$1 " /tmp/e2em2.out | cut -d' ' -f2; }
ok "kendi adresiyle gönderir" "$(g kendi)" kabul
ok "başka kutunun adresiyle gönderemez" "$(g baskasi)" red
ok "sahibi olduğu takma adla gönderebilir" "$(g takmaad-sahibi)" kabul
ok "sahibi olmadığı takma adla gönderemez" "$(g takmaad-yabanci)" red
ok "başka alan adının adresiyle gönderemez" "$(g baska-alan)" red
ok "olmayan adresle gönderemez" "$(g uydurma)" red

echo "=== 5) yönlendirme (forward)"
FW() { api -X PUT -d "$1" $B/api/v1/mail/forwards; }
ok "boş hedef reddedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"ali\",\"dests\":[]}" | err)" True
ok "kendi adresine yönlendirme reddedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"ali\",\"dests\":[\"ali@$D\"]}" | err)" True
ok "geçersiz hedef reddedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"ali\",\"dests\":[\"bozuk adres\"]}" | err)" True
ok "yinelenen hedef reddedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"ali\",\"dests\":[\"veli@$D\",\"VELI@$D\"]}" | err)" True
ok "olmayan kutu reddedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"yok\",\"dests\":[\"veli@$D\"]}" | err)" True
ok "ali -> veli (kopya tutulur)" "$(FW "{\"domain\":\"$D\",\"local\":\"ali\",\"dests\":[\"veli@$D\"],\"keep_copy\":true}" | dom "['boxes'][0]['forward']['keep_copy']")" True
ok "döngü reddedilir (veli -> ali)" "$(FW "{\"domain\":\"$D\",\"local\":\"veli\",\"dests\":[\"ali@$D\"]}" | err)" True
ok "takma ad üzerinden döngü reddedilir (veli -> info -> ali -> veli)" "$(FW "{\"domain\":\"$D\",\"local\":\"veli\",\"dests\":[\"info@$D\"]}" | err)" True
ok "dış hedefe yönlendirme kaydedilir" "$(FW "{\"domain\":\"$D\",\"local\":\"veli\",\"dests\":[\"biri@baska-alan.example\"],\"keep_copy\":true}" | dom "['boxes'][1]['forward']['dests'][0]")" "biri@baska-alan.example"
ok "yönlendirme silinir" "$(api -X DELETE $B/api/v1/mail/forwards/$D/veli | dom "['boxes'][1].get('forward')")" None
ok "olmayan yönlendirme silinemez" "$(api -X DELETE $B/api/v1/mail/forwards/$D/veli | err)" True
FW "{\"domain\":\"$D\",\"local\":\"veli\",\"dests\":[\"ali@$D\"]}" >/dev/null   # ali->veli kalktı mı? hayır: ali->veli hâlâ var, bu döngü olmalı
ok "ali->veli varken veli->ali hâlâ döngü" "$(api $B/api/v1/mail | dom "['boxes'][1].get('forward')")" None
echo "yönlendirmenin gerçek teslimi: ali'ye gelen posta veli'nin kutusuna da düşer (keep_copy)"
cat > /tmp/e2em2.py <<'PY'
import smtplib, ssl, imaplib, os, time
D, D2, PA, PB = os.environ["D"], os.environ["D2"], os.environ["PA"], os.environ["PB"]
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
s = smtplib.SMTP("127.0.0.1", 587, timeout=30); s.starttls(context=ctx); s.login("veli@"+D, PB)
s.sendmail("veli@"+D, ["ali@"+D], "From: veli@%s\r\nTo: ali@%s\r\nSubject: e2em2-fwd\r\n\r\nx\r\n" % (D, D)); s.quit()
def count(u, p):
    for _ in range(15):
        m = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx); m.login(u, p); m.select("INBOX")
        n = len(m.search(None, 'SUBJECT', '"e2em2-fwd"')[1][0].split()); m.logout()
        if n: return n
        time.sleep(2)
    return 0
print("ali", count("ali@"+D, PA)); print("veli", count("veli@"+D, PB))
PY
python3 /tmp/e2em2.py > /tmp/e2em2.out 2>&1; cat /tmp/e2em2.out
ok "ali kutusunda kopya var" "$(g ali)" 1
ok "veli kutusuna da düştü" "$(g veli)" 1
api -X DELETE $B/api/v1/mail/forwards/$D/ali >/dev/null

echo "=== 6) otomatik yanıt"
AU() { api -X PUT -d "$1" $B/api/v1/mail/autoresponders; }
ok "konu boş reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"\",\"body\":\"tatilde\"}" | err)" True
ok "ileti boş reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"Tatil\",\"body\":\"\"}" | err)" True
ok "biçimsiz bitiş tarihi reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"T\",\"body\":\"b\",\"until\":\"31/12/2030\"}" | err)" True
ok "geçmiş bitiş tarihi reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"T\",\"body\":\"b\",\"until\":\"2001-01-01\"}" | err)" True
ok "tekrar aralığı 31 reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"T\",\"body\":\"b\",\"days\":31}" | err)" True
ok "olmayan kutu reddedilir" "$(AU "{\"domain\":\"$D\",\"local\":\"yok\",\"subject\":\"T\",\"body\":\"b\"}" | err)" True
ok "olmayan yanıt silinemez" "$(api -X DELETE $B/api/v1/mail/autoresponders/$D/ali | err)" True
R=$(AU "{\"domain\":\"$D\",\"local\":\"ali\",\"subject\":\"Tatildeyim\",\"body\":\"Pazartesi donerim\",\"until\":\"2099-01-01\",\"days\":2}")
echo "$R" | J "d.get('error') or 'kaydedildi'"
SIEVE=$(echo "$R" | J "d['sieve']" 2>/dev/null || echo "$SIEVE")   # otomatik yanıt dovecot-sieve'i ilk kullanımda kurar
ok "yanıt durumda görünür" "$(echo "$R" | dom "['boxes'][0]['auto']['subject']")" Tatildeyim
ok "tekrar aralığı kaydedildi" "$(echo "$R" | dom "['boxes'][0]['auto']['days']")" 2
if [ "$SIEVE" = "True" ]; then
  ok "sieve betiği yazıldı" "$([ -s /var/vmail/$D/ali/.dovecot.sieve ] && echo var || echo yok)" var
  cat > /tmp/e2em2.py <<'PY'
import smtplib, ssl, imaplib, os, time
D, PA, PB = os.environ["D"], os.environ["PA"], os.environ["PB"]
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
s = smtplib.SMTP("127.0.0.1", 587, timeout=30); s.starttls(context=ctx); s.login("veli@"+D, PB)
s.sendmail("veli@"+D, ["ali@"+D], "From: veli@%s\r\nTo: ali@%s\r\nSubject: e2em2-vac\r\n\r\nx\r\n" % (D, D)); s.quit()
n = 0
for _ in range(20):
    m = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx); m.login("veli@"+D, PB); m.select("INBOX")
    n = len(m.search(None, 'SUBJECT', '"Tatildeyim"')[1][0].split()); m.logout()
    if n: break
    time.sleep(2)
print("yanit", n)
PY
  python3 /tmp/e2em2.py > /tmp/e2em2.out 2>&1; cat /tmp/e2em2.out
  ok "gönderen otomatik yanıtı aldı" "$(g yanit)" 1
fi
ok "yanıt kapatılır" "$(api -X DELETE $B/api/v1/mail/autoresponders/$D/ali | dom "['boxes'][0].get('auto')")" None
ok "sieve betiği silindi" "$([ -e /var/vmail/$D/ali/.dovecot.sieve ] && echo var || echo yok)" yok

echo "=== 7) parola sıfırlama"
RH=$(curl $CO -s -D - -o /tmp/e2em2.out -b cj -H "$H" -H 'X-Requested-With: x' -X POST -d "{\"domain\":\"$D\",\"local\":\"veli\"}" $B/api/v1/mail/boxes/reset)
ok "yanıt önbelleğe alınmaz" "$(echo "$RH" | tr -d '\r' | grep -ic '^cache-control: no-store')" 1
NEW=$(J "d.get('password','')" < /tmp/e2em2.out); export NEW
ok "yeni parola 20 karakter" "${#NEW}" 20
ok "yeni parola eskisinden farklı" "$([ "$NEW" != "$PB" ] && echo evet || echo hayir)" evet
ok "durum yanıtında parola yok" "$(api $B/api/v1/mail | J "d.get('password','') == ''")" True
cat > /tmp/e2em2.py <<'PY'
import imaplib, ssl, os
D, PB, NEW = os.environ["D"], os.environ["PB"], os.environ["NEW"]
ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
def tryl(p):
    try: imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=ctx).login("veli@"+D, p); return "girdi"
    except imaplib.IMAP4.error: return "red"
print("eski", tryl(PB)); print("yeni", tryl(NEW))
PY
python3 /tmp/e2em2.py > /tmp/e2em2.out 2>&1; cat /tmp/e2em2.out
ok "eski parola artık geçmez" "$(g eski)" red
ok "yeni parola geçer" "$(g yeni)" girdi
ok "olmayan kutuda sıfırlama reddedilir" "$(api -X POST -d "{\"domain\":\"$D\",\"local\":\"yok\"}" $B/api/v1/mail/boxes/reset | err)" True
ok "parola denetim günlüğüne düşmedi" "$(api $B/api/v1/audit 2>/dev/null | grep -c "$NEW")" 0
ok "parola hesap dosyasında düz metin değil" "$(grep -c "$NEW" /etc/dovecot/bektos-users)" 0

echo "=== 8) kullanım ölçümü"
ok "kutu başına used_bytes var" "$(api $B/api/v1/mail/usage | dom "['boxes']" | python3 -c "import sys,ast;b=ast.literal_eval(sys.stdin.read());print(all(isinstance(x.get('used_bytes'),int) for x in b) and len(b)==2)")" True
ok "gelen posta olan kutu 0'dan büyük" "$(api $B/api/v1/mail/usage | dom "['boxes'][0]['used_bytes'] > 0")" True

echo "=== 9) yakalama-hepsi (catch-all) takma adı"
ok "catch-all eklenir" "$(api -X POST -d "{\"domain\":\"$D\",\"local\":\"*\",\"dest\":\"ali@$D\"}" $B/api/v1/mail/aliases | dom "['aliases'][-1]['address']")" "*@$D"
ok "başka alan adına yönlendiren takma ad kaydedilir" "$(api -X POST -d "{\"domain\":\"$D\",\"local\":\"dis\",\"dest\":\"biri@baska-alan.example\"}" $B/api/v1/mail/aliases | err)" False
ok "takma ad silinir" "$(api -X DELETE $B/api/v1/mail/aliases/$D/dis | err)" False
api -X DELETE "$B/api/v1/mail/aliases/$D/%2A" >/dev/null
ok "kutu adıyla çakışan takma ad reddedilir" "$(api -X POST -d "{\"domain\":\"$D\",\"local\":\"ali\",\"dest\":\"veli@$D\"}" $B/api/v1/mail/aliases | err)" True

echo "=== 10) DNS denetimi (yalnız okuma)"
CH=$(api $B/api/v1/mail/check/$D)
ok "denetim kimlikleri" "$(echo "$CH" | J "sorted(c['id'] for c in d['checks'])" 2>/dev/null)" "['dkim', 'dmarc', 'host', 'mx', 'ptr', 'spf']"
ok "DKIM beklenen değeri var" "$(echo "$CH" | J "[c for c in d['checks'] if c['id']=='dkim'][0]['expected'].startswith('v=DKIM1')" 2>/dev/null)" True
ok "olmayan alan adı 404" "$(curl $CO -s -o /dev/null -w '%{http_code}' -b cj -H 'X-Requested-With: x' $B/api/v1/mail/check/yok-$$.example)" 404
ok "DNS yazma: Cloudflare bağlı değilse anlamlı hata" "$(api -X POST -d "{\"domain\":\"$D\"}" $B/api/v1/mail/dns | J "'error' in d or 'steps' in d")" True

echo "=== 11) alan adı silinince her şey gider"
api -X DELETE $B/api/v1/mail/domains/$D >/dev/null
ok "kutu dizini silindi" "$([ -e /var/vmail/$D ] && echo var || echo yok)" yok
ok "DKIM anahtarı silindi" "$([ -e /etc/opendkim/keys/$D ] && echo var || echo yok)" yok
ok "gönderici haritasında artık yok" "$(grep -c "@$D" /etc/postfix/bektos_sendermap)" 0
ok "dovecot hesaplarında artık yok" "$(grep -c "@$D" /etc/dovecot/bektos-users)" 0
ok "diğer alan adı etkilenmedi" "$(api $B/api/v1/mail | J "any(x['name']=='$D2' for x in d['domains'])")" True
api -X DELETE $B/api/v1/mail/domains/$D2 >/dev/null
ok "ikinci alan adı da gitti" "$(api $B/api/v1/mail | J "any(x['name'].startswith('e2em2') for x in d['domains'])")" False

echo "=== sonuç: $pass geçti, $fail başarısız"
[ "$fail" -eq 0 ]

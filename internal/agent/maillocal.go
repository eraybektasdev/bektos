package agent

import (
	"context"
	"fmt"
	"strings"
)

// Yerel gönderim (PHP mail(), sendmail komutu): Postfix bu postayı smtpd'yi atlayıp pickup ile alır, yani
// smtpd_client_*_rate_limit sınırları bu yola hiç uygulanmaz. Barındırılan bir sitenin ele geçirilmiş bir eklentisi
// sınırsız (ve DKIM imzalı) posta basabilir. PHP'nin sendmail_path'i, kullanıcı (= site) başına kayan pencerede alıcı
// sayan, her gönderimi syslog'a yazan ve sınırı aşanı reddeden küçük bir sarmalayıcıya çevrilir. Sınır ve sınırları:
// docs/mail.md ("Yerel gönderim").
const (
	sendmailWrapper  = "/usr/local/sbin/bektos-sendmail"
	sendmailState    = "/var/lib/bektos-sendmail"
	sendmailLimitCfg = "/etc/bektos-sendmail.limit"
	sendmailRealBin  = "/usr/sbin/sendmail"
	sendmailTmpDir   = "/tmp" // TMPDIR (siteden gelen ortam) bilerek kullanılmaz
	sendmailPerHour  = 300    // alıcı / kullanıcı / pencere
	sendmailWindow   = 3600
	phpSendmailIni   = "99-bektos-sendmail.ini"
)

// sendmailWrapperScript üretir. Parametreler yalnız yollar ve sayılardır (testte geçici yollarla çalıştırılır).
//
// Tasarım: kayıt dosyası kullanıcı başınadır, PHP'nin open_basedir'ının dışındaki 1733 dizinde durur (site kodu kendi
// sayacını silemez); başka bir kiracı o ada önceden dosya/bağ koyduysa sayaç YOK SAYILIR ve ileti yine gönderilir
// (başkasını engellemek yerine açık kalmak seçildi; olay günlüğe yazılır). "Hata olursa açık" kararı yalnız siteden
// TETİKLENEMEYEN hatalar için kalır: site ortamı (TMPDIR) ya da disk doldurma ile tetiklenebilen hatalarda (geçici
// dosya açılamadı, sayaç yazılamadı, stdin okunamadı) ileti REDDEDİLİR (çıkış 75). Geçici dosya her zaman sabit /tmp
// altındadır, TMPDIR yok sayılır. root sınırsızdır.
func sendmailWrapperScript(state, real, limitFile string, limit, window int) string {
	r := strings.NewReplacer("@STATE@", state, "@REAL@", real, "@LIMITFILE@", limitFile,
		"@LIMIT@", fmt.Sprint(limit), "@WINDOW@", fmt.Sprint(window), "@TMPDIR@", sendmailTmpDir)
	return r.Replace(`#!/bin/sh
# bektOS tarafından üretilir; elle değiştirmeyin.
# PHP mail() ve sendmail komutuyla yerel gönderim: kullanıcı başına kayan pencerede alıcı sınırı ve syslog kaydı.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
unset TMPDIR
STATE='@STATE@'
REAL='@REAL@'
LIMITFILE='@LIMITFILE@'
LIMIT=@LIMIT@
WINDOW=@WINDOW@

log() { logger -t bektos-sendmail -p mail.info -- "$*" 2>/dev/null || :; }

if [ "$(id -u)" = 0 ]; then exec "$REAL" "$@"; fi
user=$(id -un 2>/dev/null)
case $user in
  ''|*[!A-Za-z0-9_.-]*) log "user-unknown limit-skipped"; exec "$REAL" "$@" ;;
esac
if [ -r "$LIMITFILE" ]; then
  v=$(head -n 1 "$LIMITFILE" 2>/dev/null)
  case $v in ''|*[!0-9]*) ;; *) LIMIT=$v ;; esac
fi

tmp=$(mktemp '@TMPDIR@/bektos-sendmail.XXXXXX' 2>/dev/null) || {
  log "user=$user tmpfile-failed result=rejected"
  echo "bektOS: geçici dosya açılamadı; ileti gönderilmedi" >&2
  exit 75
}
trap 'rm -f "$tmp"' EXIT
trap 'exit 75' HUP INT TERM
cat >"$tmp" || { log "user=$user stdin-read-failed"; exit 75; }

# alıcı sayısı: -t ile başlıklardaki To/Cc/Bcc (+ Resent-*, Apparently-To) adresleri (devam satırları dahil), artı komut
# satırındaki adresler. -bm dışındaki -b kipleri (-bs: stdin'den SMTP, -bp: kuyruk listesi...) sayımı atlatır ya da
# başka kiracıların kuyruğunu gösterir; reddedilir.
tflag=0; args=0; skip=0
for x in "$@"; do
  if [ "$skip" = 1 ]; then skip=0; continue; fi
  case $x in
    -bm) ;;
    -b*)
      log "user=$user option=$x result=rejected"
      echo "bektOS: $x seçeneği desteklenmiyor; ileti gönderilmedi" >&2
      exit 64 ;;
    -t|-ti|-it) tflag=1 ;;
    -f|-r|-F|-R|-N|-V|-X|-L|-B|-C|-O) skip=1 ;;
    -*) ;;
    *@*) args=$((args+1)) ;;
  esac
done
hdr=0
if [ "$tflag" = 1 ]; then
  # Postfix: Resent-To/Cc/Bcc varsa YALNIZ onları alıcı alır, başlık adıyla iki nokta arasındaki boşluk serbesttir
  # ("Bcc : x"), başlık yalnız GERÇEKTEN boş satırla biter (yalnız boşluktan oluşan satır önceki başlığın devamıdır).
  # Hepsini toplamak güvenli yönde fazla sayar.
  hdr=$(awk '
    { sub(/\r$/, "") }
    /^$/ { exit }
    /^[ \t]/ { if (cur) { s = $0; c += gsub(/@/, "@", s) } next }
    { cur = (tolower($0) ~ /^(to|cc|bcc|resent-to|resent-cc|resent-bcc|apparently-to)[ \t]*:/); if (cur) { s = $0; c += gsub(/@/, "@", s) } }
    END { print c + 0 }' "$tmp" 2>/dev/null)
  case $hdr in ''|*[!0-9]*) hdr=0 ;; esac
fi
n=$((hdr+args))
[ "$n" -ge 1 ] || n=1

now=$(date +%s)
f="$STATE/$user"
if [ -L "$f" ] || { [ -e "$f" ] && [ ! -O "$f" ]; }; then
  log "user=$user counter-file-foreign limit-skipped"
  "$REAL" "$@" <"$tmp"
  exit $?
fi
used=0
if [ -f "$f" ]; then
  used=$(awk -v t=$((now-WINDOW)) '$1>=t { s += $2 } END { print s + 0 }' "$f" 2>/dev/null)
  case $used in ''|*[!0-9]*) used=0 ;; esac
fi
if [ "$LIMIT" -gt 0 ] && [ $((used+n)) -gt "$LIMIT" ]; then
  log "user=$user recipients=$n window_total=$used limit=$LIMIT result=rejected"
  echo "bektOS: yerel e-posta sınırı aşıldı (son $((WINDOW/60)) dakikada en çok $LIMIT alıcı); ileti gönderilmedi" >&2
  exit 75
fi
if ! ( umask 077; printf '%s %s\n' "$now" "$n" >>"$f" ) 2>/dev/null; then
  log "user=$user counter-write-failed result=rejected"
  echo "bektOS: gönderim kaydı yazılamadı; ileti gönderilmedi" >&2
  exit 75
fi
if [ -f "$f" ] && [ "$(wc -l <"$f" | tr -d ' ')" -gt 200 ]; then
  awk -v t=$((now-WINDOW)) '$1>=t' "$f" >"$f.$$" 2>/dev/null && mv -f "$f.$$" "$f" || rm -f "$f.$$"
fi

"$REAL" "$@" <"$tmp"
rc=$?
res=sent
[ "$rc" = 0 ] || res="failed($rc)"
log "user=$user recipients=$n window_total=$((used+n)) limit=$LIMIT result=$res"
exit $rc
`)
}

func phpSendmailIniText() string {
	return "; bektOS tarafından üretilir; elle değiştirmeyin.\n; Yerel gönderim kullanıcı başına sınırlanır ve günlüğe yazılır (docs/mail.md).\n" +
		"sendmail_path = \"" + sendmailWrapper + " -t -i\"\n"
}

// putText writes path unless it already holds the text. OSHost.Run (cat) trims its output, so both sides are trimmed
// (sameDropIn); a plain == rewrote the file, and reloaded PHP-FPM, on every call. Reports whether anything was written.
func (l *Linux) putText(ctx context.Context, path, text string, mode uint32) (bool, error) {
	if cur, e := l.H.Run(ctx, "", "cat", "--", path); e == nil && sameDropIn(cur, text) {
		return false, nil
	}
	return true, l.H.WriteFile(path, []byte(text), osMode(mode))
}

// mailLocalLimit installs the sendmail wrapper and points every installed PHP version (FPM and CLI) at it. Idempotent
// and cheap when nothing changed. The returned strings are warnings; a failure here never stops the mail setup.
func (l *Linux) mailLocalLimit(ctx context.Context) []string {
	var warn []string
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "0755", "-o", "root", "-g", "root", "/usr/local/sbin"); e != nil {
		return []string{"UYARI: yerel gönderim sınırı kurulamadı: " + shortErr(e)}
	}
	if _, e := l.H.Run(ctx, "", "install", "-d", "-m", "1733", "-o", "root", "-g", "root", sendmailState); e != nil {
		return []string{"UYARI: yerel gönderim sayaç dizini açılamadı: " + shortErr(e)}
	}
	if _, e := l.putText(ctx, sendmailWrapper, sendmailWrapperScript(sendmailState, sendmailRealBin, sendmailLimitCfg, sendmailPerHour, sendmailWindow), 0o755); e != nil {
		return []string{"UYARI: yerel gönderim sarmalayıcısı yazılamadı: " + shortErr(e)}
	}
	for _, v := range l.phpVersions(ctx) {
		if w := l.mailLocalPHP(ctx, v); w != "" {
			warn = append(warn, w)
		}
	}
	return warn
}

// mailLocalPHP points one PHP version at the wrapper (FPM is reloaded only when its drop-in changed; the CLI reads it
// on its next start). A version installed after the mail setup is covered the same way by phpInstall.
func (l *Linux) mailLocalPHP(ctx context.Context, ver string) string {
	if !validPHPVer(ver) {
		return ""
	}
	sapis := []string{"cli", "fpm"}
	if rhelFamily {
		sapis = []string{"fpm"} // RHEL'de cli ve fpm aynı /etc/php.d dizinini okur
	}
	for _, sapi := range sapis {
		dir := phpIniDir(ver, sapi)
		if _, e := l.H.Run(ctx, "", "test", "-d", dir); e != nil {
			continue
		}
		changed, e := l.putText(ctx, dir+"/"+phpSendmailIni, phpSendmailIniText(), 0o644)
		if e != nil {
			return "UYARI: PHP " + ver + " için yerel gönderim sınırı yazılamadı: " + shortErr(e)
		}
		if changed && sapi == "fpm" {
			if e := l.reloadPHP(ctx, ver); e != nil {
				return "UYARI: php" + ver + "-fpm yeniden yüklenemedi (yerel gönderim sınırı yeniden başlatmada devreye girer): " + shortErr(e)
			}
		}
	}
	return ""
}

// mailLocalHook is for PHP versions installed after the mail setup: nothing happens when the wrapper is not installed.
func (l *Linux) mailLocalHook(ctx context.Context, ver string) string {
	if _, e := l.H.Run(ctx, "", "test", "-x", sendmailWrapper); e != nil {
		return ""
	}
	return l.mailLocalPHP(ctx, ver)
}

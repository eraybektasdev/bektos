#!/usr/bin/env bash
# Konteyner içinde (test/e2e-all.sh). PHP sürümü kurulumu: ajan üzerinden apt ile ek PHP kurma, siteyi o sürüme geçirme, geri alma.
# wp.localhost YALNIZ geçiş hedefidir; sürüm ve ayarlar her koşulda (trap) özgün hâline döndürülür, betiğin kurduğu sürüm kaldırılır.
# apt çalışamazsa (ağ yok / depo sunmuyor) kurulum adımları "SKIP" yazar ve FAIL sayılmaz.
set -u
[ -d /etc/php ] || { echo "ATLANDI: RHEL ailesinde PHP sürümü dağıtımın tek sürümüdür; sürüm yöneticisi salt okunurdur (docs/almalinux.md)"; exit 0; }
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
CJ=$(mktemp /tmp/e2e-phpinst-cj.XXXXXX)
curl $CO -s -c $CJ -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b $CJ -c $CJ -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
pass=0; fail=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: beklenen '$3', gelen '$2'"; fail=$((fail+1)); fi; }
has() { if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: '$3' yok: $(printf '%s' "$2" | cut -c1-200)"; fail=$((fail+1)); fi; }

D=wp.localhost
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='$D')" 2>/dev/null)
if [ -z "${SID:-}" ]; then echo "SKIP $D yok"; rm -f $CJ; exit 0; fi
SP=$B/api/v1/sites/$SID/php
PID=w$(printf '%s' "$D" | sha256sum | cut -c1-11) # agent: ident(domain) = "w" + sha256(domain)[:11]; havuz dosyası $PID.conf
code() { curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/; }

ORIG_VER=$(api $SP | J "d['version']")
ORIG_SET=$(api $SP | J "__import__('json').dumps(d['settings'])")
ORIG_CODE=$(code)
INSTALLED_BY_US=""
echo "özgün: php$ORIG_VER ayarlar=$ORIG_SET http=$ORIG_CODE"

wait_job() { # $1 saniye üst sınır; çıktı: son iş durumu
  local i=0 st
  while [ $i -lt $(( $1 / 5 )) ]; do
    st=$(api $B/api/v1/system/php/status | J "(d['job'] or {}).get('state','none')")
    [ "$st" != running ] && { echo "$st"; return; }
    sleep 5; i=$((i+1))
  done
  echo timeout
}
restore() {
  local cur
  cur=$(api $SP | J "d['version']" 2>/dev/null)
  if [ -n "$ORIG_VER" ] && [ "$cur" != "$ORIG_VER" ]; then
    api -X PUT -d "{\"version\":\"$ORIG_VER\",\"settings\":$ORIG_SET}" $SP >/dev/null
  fi
  if [ -n "$INSTALLED_BY_US" ]; then
    wait_job 600 >/dev/null
    api -X POST -d "{\"version\":\"$INSTALLED_BY_US\",\"confirm\":\"php$INSTALLED_BY_US\"}" $B/api/v1/system/php/remove >/dev/null
    wait_job 400 >/dev/null
  fi
  rm -f $CJ
}
trap restore EXIT

echo "=== 1) liste ve doğrulamalar"
LIST=$(api $B/api/v1/system/php)
ok "liste: izinli sürümler var" "$(echo "$LIST" | J "len([v for v in d['versions'] if v['managed']])>0")" True
ok "liste: özgün sürüm kurulu ve varsayılan/havuzlu" "$(echo "$LIST" | J "any(v['version']=='$ORIG_VER' and v['installed'] for v in d['versions'])")" True
ok "site php bilgisinde kurulu listesi özgün sürümü içerir" "$(api $SP | J "'$ORIG_VER' in d['installed']")" True
has "onaysız kurulum reddedilir" "$(api -X POST -d '{"version":"8.4"}' $B/api/v1/system/php/install)" 'confirm'
has "izinli listede olmayan sürüm reddedilir" "$(api -X POST -d '{"version":"5.6","confirm":"php5.6"}' $B/api/v1/system/php/install)" 'izinli'
has "geçersiz sürüm (yol) reddedilir" "$(api -X POST -d '{"version":"../x","confirm":"php../x"}' $B/api/v1/system/php/remove)" 'izinli'
RB=$(api -X POST -d "{\"version\":\"$ORIG_VER\",\"confirm\":\"php$ORIG_VER\"}" $B/api/v1/system/php/remove)
echo "kullanımdaki sürümü kaldırma: $(echo "$RB" | cut -c1-150)"
ok "kullanımdaki/varsayılan sürüm kaldırılamaz" "$(echo "$RB" | J "'error' in d")" True
ok "kurulu olmayan sürüme geçiş reddedilir" "$(api -X PUT -d '{"version":"7.4","settings":{}}' $SP | J "'error' in d")" True
ok "geçersiz sürüme geçiş sonrası sürüm değişmedi" "$(api $SP | J "d['version']")" "$ORIG_VER"

echo "=== 2) kurulacak sürümü seç"
CAND=$(echo "$LIST" | J "next((v['version'] for v in d['versions'] if v['can_install']),'')")
EXTRA=$(echo "$LIST" | J "next((v['version'] for v in d['versions'] if v['installed'] and v['version']!='$ORIG_VER' and v['managed']),'')")
TARGET=""
if [ -n "$CAND" ]; then
  if ! curl -s -m 10 -o /dev/null -I http://archive.ubuntu.com/ 2>/dev/null && ! curl -s -m 10 -o /dev/null -I https://deb.debian.org/ 2>/dev/null; then
    echo "SKIP apt kurulumu: ağ yok"
  else
    echo "kurulacak: php$CAND"
    R=$(api -X POST -d "{\"version\":\"$CAND\",\"confirm\":\"php$CAND\"}" $B/api/v1/system/php/install)
    if echo "$R" | J "'error' in d" | grep -q True; then
      echo "SKIP kurulum başlatılamadı: $(echo "$R" | J "d['error']" | cut -c1-150)"
    else
      INSTALLED_BY_US=$CAND
      ST=$(wait_job 540)
      if [ "$ST" = done ]; then
        echo "PASS kurulum işi tamamlandı"; pass=$((pass+1)); TARGET=$CAND
        ok "kurulum sonrası sürüm kurulu" "$(api $B/api/v1/system/php | J "any(v['version']=='$CAND' and v['installed'] for v in d['versions'])")" True
        has "yinelenen kurulum reddedilir" "$(api -X POST -d "{\"version\":\"$CAND\",\"confirm\":\"php$CAND\"}" $B/api/v1/system/php/install)" 'zaten kurulu'
      else
        ERR=$(api $B/api/v1/system/php/status | J "(d['job'] or {}).get('error','')" | cut -c1-200)
        echo "SKIP kurulum tamamlanmadı ($ST): $ERR"
        if [ "$ST" = timeout ]; then # iş hâlâ sürüyor olabilir: sürüm trap'te beklenip kaldırılır
          echo "FAIL kurulum zaman aşımı"; fail=$((fail+1))
        else
          INSTALLED_BY_US=""
        fi
      fi
    fi
  fi
else
  echo "SKIP kurulabilir sürüm yok (depo sunmuyor / hepsi kurulu / süresi dolmuş)"
fi
[ -z "$TARGET" ] && [ -n "$EXTRA" ] && TARGET=$EXTRA && echo "kurulum yerine zaten kurulu php$EXTRA ile geçiş sınanır"

echo "=== 3) siteyi geçir ve geri al"
if [ -z "$TARGET" ]; then
  echo "SKIP geçiş: ek PHP sürümü yok"
else
  R=$(api -X PUT -d "{\"version\":\"$TARGET\",\"settings\":$ORIG_SET}" $SP)
  if echo "$R" | J "'error' in d" | grep -q True; then
    echo "FAIL geçiş: $(echo "$R" | J "d['error']" | cut -c1-200)"; fail=$((fail+1))
  else
    ok "geçiş sonrası sürüm" "$(api $SP | J "d['version']")" "$TARGET"
    ok "site yanıt veriyor (<500)" "$([ "$(code)" -lt 500 ] && [ "$(code)" -gt 0 ] && echo yes || echo no)" yes
    ok "havuz yeni sürümde" "$(ls /etc/php/$TARGET/fpm/pool.d 2>/dev/null | grep -c "^$PID\.conf$")" 1
    ok "havuz eski sürümde kalmadı" "$(ls /etc/php/$ORIG_VER/fpm/pool.d 2>/dev/null | grep -c "^$PID\.conf$")" 0
    if [ "$TARGET" = "$INSTALLED_BY_US" ]; then
      RB=$(api -X POST -d "{\"version\":\"$TARGET\",\"confirm\":\"php$TARGET\"}" $B/api/v1/system/php/remove)
      ok "havuzu olan sürüm kaldırılamaz" "$(echo "$RB" | J "'error' in d")" True
    fi
    R=$(api -X PUT -d "{\"version\":\"$ORIG_VER\",\"settings\":$ORIG_SET}" $SP)
    ok "geri alma hatasız" "$(echo "$R" | J "'error' in d")" False
    ok "geri alma sonrası sürüm" "$(api $SP | J "d['version']")" "$ORIG_VER"
    ok "geri alma sonrası site yanıtı" "$(code)" "$ORIG_CODE"
    ok "ayarlar korundu" "$(api $SP | J "__import__('json').dumps(d['settings'])")" "$ORIG_SET"
  fi
fi

echo "=== 4) betiğin kurduğu sürümü kaldır"
if [ -n "$INSTALLED_BY_US" ]; then
  R=$(api -X POST -d "{\"version\":\"$INSTALLED_BY_US\",\"confirm\":\"php$INSTALLED_BY_US\"}" $B/api/v1/system/php/remove)
  if echo "$R" | J "'error' in d" | grep -q True; then
    echo "FAIL kaldırma başlamadı: $(echo "$R" | J "d['error']" | cut -c1-200)"; fail=$((fail+1))
  else
    ok "kaldırma işi" "$(wait_job 400)" done
    ok "sürüm artık kurulu değil" "$(api $B/api/v1/system/php | J "any(v['version']=='$INSTALLED_BY_US' and v['installed'] for v in d['versions'])")" False
    INSTALLED_BY_US=""
  fi
fi
ok "son durum: site özgün PHP sürümünde" "$(api $SP | J "d['version']")" "$ORIG_VER"
echo "=== özet: $pass PASS, $fail FAIL"
[ $fail -eq 0 ]

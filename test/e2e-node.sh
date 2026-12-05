#!/usr/bin/env bash
# Konteyner içinde çalışır: giriş yap, Node uygulaması deploy et, sonucu doğrula.
H='Content-Type: application/json'; cd /tmp
curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' localhost:8443/api/v1/login >/dev/null
echo "--- create"
curl -s -m 900 -b cj -H "$H" -d '{"domain":"app.localhost","kind":"node","repo_url":"https://github.com/heroku/node-js-getting-started","branch":"main","env":{"GREETING":"merhaba"}}' localhost:8443/api/v1/sites; echo
echo "--- verify"
echo "https: $(curl --resolve app.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code}' https://app.localhost/)"
echo "www:   $(curl --resolve www.app.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code} -> %{redirect_url}' https://www.app.localhost/)"
systemctl list-units 'bektos-app-*' --no-legend
echo "env mode: $(stat -c '%a %U' /srv/sites/app.localhost/.env)"
ls -la /srv/sites/app.localhost/releases /srv/sites/app.localhost/current | head
echo "--- redeploy"
curl -s -m 900 -b cj -X POST -H "$H" -d '{}' localhost:8443/api/v1/sites/2/deploy; echo
echo "--- logs"
curl -s -b cj localhost:8443/api/v1/sites/2/logs | head -c 600; echo

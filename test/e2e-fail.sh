#!/usr/bin/env bash
H='Content-Type: application/json'; cd /tmp
curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' localhost:8443/api/v1/login >/dev/null
echo "--- bad repo"
curl -s -m 300 -b cj -H "$H" -d '{"domain":"bad.localhost","kind":"node","repo_url":"https://github.com/bektos-nonexistent/nope-nope","branch":"main"}' localhost:8443/api/v1/sites | head -c 400; echo
echo "leftover dir:   $(ls /srv/sites | grep -c bad)"
echo "leftover caddy: $(ls /etc/caddy/sites | grep -c bad)"
echo "leftover unit:  $(ls /etc/systemd/system | grep -c bektos-app)  (1 beklenir: app.localhost)"
echo "sites in db:    $(curl -s -b cj localhost:8443/api/v1/sites | grep -o '"domain":"[^"]*"' | tr '\n' ' ')"
echo "--- unsafe repo"
curl -s -b cj -H "$H" -d '{"domain":"x.localhost","kind":"node","repo_url":"https://user:pw@github.com/a/b"}' localhost:8443/api/v1/sites; echo
echo "--- delete node site"
curl -s -b cj -H 'X-Requested-With: x' -X DELETE 'localhost:8443/api/v1/sites/2?confirm_domain=app.localhost'; echo
echo "dir=$(ls /srv/sites | grep -c app) unit=$(ls /etc/systemd/system | grep -c bektos-app) caddy=$(ls /etc/caddy/sites | grep -c app) listening20000=$(ss -ltn | grep -c ':20000')"

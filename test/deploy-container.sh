#!/usr/bin/env bash
# Builds linux/arm64 binaries and installs them in the Docker test container (bektos-test), then restarts
# the services. Usage: test/deploy-container.sh [paneld|panel-agent|both]   (default: both)
# The web UI is embedded: run test/build-ui.sh first when web/ changed.
set -euo pipefail
cd "$(dirname "$0")/.."
which=${1:-both}
bins=()
case "$which" in
  paneld) bins=(paneld) ;;
  panel-agent) bins=(panel-agent) ;;
  both) bins=(paneld panel-agent) ;;
  *) echo "usage: $0 [paneld|panel-agent|both]" >&2; exit 2 ;;
esac
mkdir -p bin/linux
for b in "${bins[@]}"; do
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "bin/linux/$b" "./cmd/$b"
  docker cp "bin/linux/$b" "bektos-test:/usr/local/bin/$b.new"
  docker exec bektos-test mv "/usr/local/bin/$b.new" "/usr/local/bin/$b"
done
docker exec bektos-test systemctl restart bektos-agent bektos
for i in $(seq 1 20); do
  if docker exec bektos-test bash -c 'systemctl is-active --quiet bektos && systemctl is-active --quiet bektos-agent && curl -s -o /dev/null localhost:8443/'; then echo "deployed: ${bins[*]}"; exit 0; fi
  sleep 1
done
echo "services did not come up" >&2; docker exec bektos-test journalctl -u bektos -u bektos-agent -n 30 --no-pager >&2 || true
exit 1

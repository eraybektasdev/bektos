#!/usr/bin/env bash
# Builds the Next.js UI and copies it into internal/ui/dist (embedded by paneld; the directory is git-ignored).
set -euo pipefail
cd "$(dirname "$0")/.."
(cd web && npm run build)
rm -rf internal/ui/dist
cp -R web/out internal/ui/dist
touch internal/ui/dist/.gitkeep
go build ./... && echo "ui embedded"

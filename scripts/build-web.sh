#!/usr/bin/env sh
# Build the frontend and copy the output to internal/web/dist (for go:embed).
set -e
cd "$(dirname "$0")/.."

echo ">> building web ..."
(cd web && npm install --silent && npm run build)

echo ">> copying dist to internal/web/dist ..."
rm -rf internal/web/dist
mkdir -p internal/web/dist
cp -r web/dist/. internal/web/dist/

echo ">> done. dist ready for go:embed."
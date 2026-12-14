#!/usr/bin/env bash
# Builds the userd binary used by the end-to-end tests (e2e/.bin/userd).
#
# The web UI must be built before (cd ui && npm ci && npm run build) since
# it's embedded into the binary. The mail templates are not needed by the
# tests, so a placeholder is used if they have not been built.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="${1:-$ROOT/e2e/.bin/userd}"
MAIL_DIR="$ROOT/internal/tmpl/templates/mail"

if [ ! -f "$ROOT/cmds/userd/static/ui/index.html" ]; then
  echo "error: the web UI has not been built, run: (cd ui && npm ci && npm run build)" >&2
  exit 1
fi

if [ ! -d "$MAIL_DIR" ]; then
  mkdir "$MAIL_DIR"
  # only remove what this script created
  trap 'rm -r "$MAIL_DIR"' EXIT
  echo '{{ define "placeholder" }}e2e{{ end }}' > "$MAIL_DIR/placeholder.html"
fi

mkdir -p "$(dirname "$OUT")"
cd "$ROOT"
CGO_ENABLED=1 go build -tags sqlite_foreign_keys -o "$OUT" ./cmds/userd
echo "built $OUT"

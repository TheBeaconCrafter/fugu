#!/bin/sh
# Entrypoint of the Fugu demo container: seed demo data, then run the panel.
set -e

: "${PUFFER_CONFIG:=/var/lib/fugu/config.json}"
export PUFFER_CONFIG

mkdir -p /var/lib/fugu/logs
if [ ! -f "$PUFFER_CONFIG" ]; then
  cp /etc/fugu/config.demo.json "$PUFFER_CONFIG"
fi

if [ "${FUGU_DEMO_SEED:-1}" = "1" ]; then
  # FUGU_DEMO=1 is set in the image, so the seeder's production guard passes.
  fugu demo seed --password "${FUGU_DEMO_PASSWORD:-fugudemo}"
fi

cat <<BANNER

  Fugu demo is starting on http://localhost:8080
  Login: admin@fugu.local / ${FUGU_DEMO_PASSWORD:-fugudemo}

BANNER

exec fugu run

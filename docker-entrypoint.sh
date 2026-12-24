#!/bin/sh
# Verify the read-only mounted config.yaml is readable, then drop privileges to run the server.
# The config path comes from the command line (Dockerfile CMD: -config /app/config.yaml), not env vars.
set -eu

CONFIG="/app/config.yaml"
prev=""
for arg in "$@"; do
  case "$prev" in
    -config) CONFIG="$arg" ;;
  esac
  case "$arg" in
    -config=*) CONFIG="${arg#-config=}" ;;
  esac
  prev="$arg"
done

if [ "$(id -u)" = "0" ]; then
  mkdir -p /data
  chown -R llmstack:llmstack /data
  if ! su-exec llmstack test -r "$CONFIG"; then
    echo "llmstack: config file $CONFIG is missing or not readable by user llmstack (uid 10001)." >&2
    echo "llmstack: put config.yaml at $CONFIG (copy config.example.yaml) and ensure it is world-readable, e.g. chmod 644 config.yaml." >&2
    exit 1
  fi
  exec su-exec llmstack /app/llmstack "$@"
fi

if [ ! -r "$CONFIG" ]; then
  echo "llmstack: config file $CONFIG is missing or unreadable." >&2
  exit 1
fi
exec /app/llmstack "$@"

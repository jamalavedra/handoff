#!/usr/bin/env bash
# Runs the instrumented tests on the connected emulator, against a fresh demo workspace.
# usage: ci/test.sh <handoff binary> <empty database's URL>
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
python3 ci/demo.py "$1" "$2" "$tmp/who.json" >"$tmp/server.log" 2>&1 &
demo=$!
trap 'kill $demo 2>/dev/null || true' EXIT
until [ -s "$tmp/who.json" ]; do
  if ! kill -0 $demo 2>/dev/null; then
    tail -30 "$tmp/server.log"
    exit 1
  fi
  sleep 0.5
done
args=()
while IFS='=' read -r name value; do
  args+=("-Pandroid.testInstrumentationRunnerArguments.$name=$value")
done < <(python3 -c 'import json, sys; print("\n".join(f"{k}={v}" for k, v in json.load(open(sys.argv[1])).items()))' "$tmp/who.json")
./gradlew --console=plain connectedDebugAndroidTest "${args[@]}"

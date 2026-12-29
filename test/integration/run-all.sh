#!/usr/bin/env bash
# Runs every compatibility script against $BIN_IMAGE and fails if any fails.
# With arguments, only the scripts named: run-all.sh cli sigv4
# The crash tests are separate (crash.sh) because they need Go on the host.
set -uo pipefail
DIR=$(dirname "$0")
failed=()
if [ $# -eq 0 ]; then
  set -- cli tls sigv4 buckets objects list multipart versioning admin import replication dropzone identity
fi
for script in "$@"; do
  echo "=== $script"
  WORK=$(mktemp -d) bash "$DIR/$script.sh" || failed+=("$script")
done
if [ ${#failed[@]} -gt 0 ]; then
  echo "FAILED: ${failed[*]}"
  exit 1
fi
echo "all integration scripts passed"

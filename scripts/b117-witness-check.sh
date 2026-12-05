#!/usr/bin/env bash
# Runs the B117 tests with witness recording on, then reconciles the result
# with docs/plan/bugs/B117.assertion-inventory.json. Fails on a missing,
# unknown, misattributed or stale witness.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 022
identity() {
  if [[ -n "$(git ls-files --others --exclude-standard)" ]]; then
    printf '%s\n' 'B117 witness identity requires all non-ignored files to be tracked' >&2
    return 1
  fi
  printf '%s %s' "$(git rev-parse HEAD)" "$( (git diff HEAD; git status --porcelain) | sha256sum | cut -c1-16)"
}
before="$(identity)"
witnesses="$(mktemp)"
trap 'rm -f "$witnesses"' EXIT
printf 'identity=%s\n' "$before" >"$witnesses"
B117_WITNESS_FILE="$witnesses" go test -count=1 -run 'B117' \
  ./tests/contracts ./internal/services ./internal/runner ./internal/viewer/server ./internal/cli/commands ./internal/api/... >/dev/null
go run ./tests/b117witness/cmd/check docs/plan/bugs/B117.assertion-inventory.json "$witnesses" "$(identity)"

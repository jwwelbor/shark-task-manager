#!/bin/sh
# Preserve the selected lease's ownership on every preparation failure.
set -u
if [ "$#" -ne 7 ]; then
    echo 'usage: bug-file-preapply.sh result output baseline workdir run-id entity session' >&2
    exit 2
fi
if ! script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd); then
    shark release "$6" --session "$7" || echo 'could not release matching lease' >&2
    exit 1
fi
if ! validation=$(shark run "$6" --validate-result "$1" --session "$7" --json); then
    shark release "$6" --session "$7" || echo 'could not release matching lease' >&2
    exit 1
fi
if ! digest=$(printf '%s' "$validation" | jq -er '.sha256 | select(test("^[0-9a-f]{64}$"))'); then
    shark release "$6" --session "$7" || echo 'could not release matching lease' >&2
    exit 1
fi
if ! python3 "$script_dir/bug-file-preapply.py" --result "$1" --output "$2" \
    --baseline "$3" --workdir "$4" --run-id "$5" --entity "$6" --expected-sha256 "$digest"; then
    shark release "$6" --session "$7" || echo 'could not release matching lease' >&2
    exit 1
fi

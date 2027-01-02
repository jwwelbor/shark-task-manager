#!/bin/sh
# usage: apply.sh KEY REPLY-FILE   (acts on a fresh scratch copy of the Shark db)
set -e
S=/tmp/claude-1000/s/551366167272/scratchpad
R=/home/jwwel/projects/wwgm
C=$S/sharkcopy
rm -r "$C" 2>/dev/null || true
mkdir -p "$C/docs"
cp $R/.sharkconfig.json "$C/"
sqlite3 $R/shark-tasks.db ".backup $C/shark-tasks.db"
cp -r $R/docs/plan "$C/docs/"
cd "$C"
git init -q .

git add -A; git -c user.name=x -c user.email=x@example.invalid commit -qm x
FAKE_REPLY="$2" PATH="$S/fake:$PATH" $S/shark-dbg run "$1" --once --route "${ROUTE:-claude:sonnet}" --workdir "$C" 2>&1 | grep -v heartbeat | tail -8 | cut -c1-900

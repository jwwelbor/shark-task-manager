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
$S/shark-dbg claim "$1" --session dbg-session 2>&1 | tail -2
$S/shark-dbg run "$1" --apply-result "$2" --run-id 11111111-2222-3333-4444-555555555555 --session dbg-session 2>&1 | tail -15

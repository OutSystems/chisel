#!/usr/bin/env bash
# One-time per-clone setup so .gitattributes `merge=ours` rules work.
#
# The `ours` merge driver is not built into git and git config cannot be
# committed, so every clone needs this. Without it, syncing from upstream
# silently overwrites OutSystems-owned files such as .github/workflows/ci.yml.
set -euo pipefail

git config merge.ours.driver true
echo "✅ merge.ours.driver = $(git config --get merge.ours.driver)"

if ! git remote get-url upstream >/dev/null 2>&1; then
  echo "ℹ️  No 'upstream' remote. Add it with:"
  echo "    git remote add upstream https://github.com/jpillora/chisel.git"
else
  echo "✅ upstream = $(git remote get-url upstream)"
fi

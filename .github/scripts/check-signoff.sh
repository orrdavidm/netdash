#!/usr/bin/env bash
# Checks that every commit in BASE..HEAD has a Signed-off-by line with its
# author's email (see "Sign your work" in CONTRIBUTING.md). Bots are skipped,
# since only people can certify the DCO. So are the commits in UPSTREAM, if it's
# given: netdash merges Bield's releases, and Bield checked those itself.
#
# Usage: check-signoff.sh BASE HEAD [UPSTREAM]
set -euo pipefail

base=$1
head=$2
range=("$base..$head")
if [ -n "${3:-}" ]; then
  range+=("^$3")
fi
unsigned=0

for commit in $(git rev-list --no-merges "${range[@]}"); do
  email=$(git show -s --format='%ae' "$commit")
  case $email in
    *'[bot]@users.noreply.github.com') continue ;;
  esac
  trailers=$(git show -s --format='%(trailers:key=Signed-off-by,valueonly)' "$commit")
  if ! grep -qiF "<$email>" <<<"$trailers"; then
    git show -s --format='%h %s' "$commit"
    unsigned=$((unsigned + 1))
  fi
done

if [ "$unsigned" -gt 0 ]; then
  echo "::error::$unsigned commit(s) above have no Signed-off-by line with the author's email. \"Sign your work\" in CONTRIBUTING.md shows how to fix that."
  exit 1
fi
echo "Every commit is signed off."

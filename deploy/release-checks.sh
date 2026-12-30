#!/usr/bin/env bash
# The checks of a release before Art is asked (spec 017 R7, R11). The release workflow runs
# it from main, never from the tag.
#
#   release-checks.sh <tag> pushed|by-hand
#
# Exits non-zero at the first check that fails and says which one. Otherwise it writes to
# $GITHUB_OUTPUT: sha, the tag's commit; state, what production runs (release-state.sh); and
# older and newer, the versions for old-tests.sh, or `none` when there is nothing to test.
# Needs GH_TOKEN, gh, jq, curl and a checkout of main with all history and tags.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tag=${1:-} started=${2:-}
case "$started" in pushed | by-hand) ;; *) echo "usage: release-checks.sh <tag> pushed|by-hand" >&2; exit 2 ;; esac
HOST=${HOST:-$(sed -n 's/^HOST=//p' "$here/overlays/production/production.env")}
# shellcheck source=release-state.sh
. "$here/release-state.sh"

say() { printf '%s\n' "$*" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"; }
refuse() { say "- **refused, nothing changed:** $*"; exit 1; }
unknown() { say "- **stopped, nothing changed:** GitHub didn't answer $*. Run this again."; exit 1; }

# passed_on_staging <sha>: in an attempt of CI's own run on main for this commit, the step
# that runs verify.sh succeeded. A green job isn't enough: a skipped deploy is green too.
passed_on_staging() {
  local runs run jobs
  runs=$(gh api "repos/$REPO/actions/workflows/ci.yml/runs?head_sha=$1&branch=main&event=push&per_page=100" |
    jq -r --arg sha "$1" '.workflow_runs[] | select(.head_sha == $sha and .head_branch == "main" and .event == "push") | .id') ||
    unknown "which CI runs \`$1\` had"
  for run in $runs; do
    jobs=$(gh api --paginate "repos/$REPO/actions/runs/$run/jobs?filter=all&per_page=100") || unknown "what CI run $run did"
    if jq -se '[.[].jobs[] | select(.name == "Deploy to staging") | .steps[]
        | select(.name | startswith("Check the environment")) | .conclusion == "success"] | any' <<<"$jobs" >/dev/null; then
      return 0
    fi
  done
  return 1
}

say "### Checks for \`$tag\`"
number='(0|[1-9][0-9]*)'
[[ "$tag" =~ ^v$number\.$number\.$number$ ]] || refuse "the tag's name must be vX.Y.Z, three numbers without leading zeros"
sha=$(git rev-parse -q --verify "refs/tags/$tag^{commit}") || refuse "there is no tag \`$tag\`"
git merge-base --is-ancestor "$sha" HEAD || refuse "\`$sha\` is not on main"
passed_on_staging "$sha" ||
  refuse "\`$sha\` was not deployed to staging and checked there. If its CI is still running, run this again afterwards. If staging skipped it for a newer commit, tag that one"

state=$(production_state) || unknown "what production runs"
read -r live schema <<<"$state"
say "- commit: \`$sha\`, on main and checked on staging"
say "- live: \`$live\`, database migrated by: \`$schema\`"

kind=release
if [ "$live" != none ] && ! git merge-base --is-ancestor "$live" "$sha"; then
  older_than "$sha" "$live" || refuse "neither of \`$sha\` and the live \`$live\` contains the other"
  [ "$started" = by-hand ] ||
    refuse "\`$sha\` doesn't contain the live \`$live\`. To go back to it, start the workflow by hand with this tag"
  kind=rollback
fi

# R10: the older code must work on the schema that it will meet.
if [ "$schema" != none ] && older_than "$sha" "$schema"; then
  older=$sha newer=$schema # this version starts on the newer schema, and nothing is migrated
elif [ "$live" = none ] || [ "$live" = "$sha" ]; then
  older=none newer=none
else
  older=$live newer=$sha # the live version serves during the rollout, and after a failed one
fi
say "- **$kind** of \`$tag\`; tests of the older version: ${older:0:7} on the schema of ${newer:0:7}"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
  printf '%s\n' "sha=$sha" "state=$state" "older=$older" "newer=$newer" >>"$GITHUB_OUTPUT"
fi

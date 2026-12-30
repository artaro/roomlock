# shellcheck shell=bash
# What production runs, for release-checks.sh and deploy.sh (spec 017 section 6.3). Both
# source this file and compare its answer, so a deploy notices what changed in between (R12).
#
# A deploy writes two commit statuses: `production/live` once a version serves, and
# `production/schema` just before a version migrates the database. That migration may have
# failed, so deploy.sh also asks the database. Needs gh, jq, curl, HOST and a checkout with
# all of main and its tags.

REPO=${GITHUB_REPOSITORY:-artaro/roomlock}

is_sha() { [[ "$1" =~ ^[0-9a-f]{40}$ ]]; }

# older_than <a> <b>: a comes before b on main, and isn't b.
older_than() { [ "$1" != "$2" ] && git merge-base --is-ancestor "$1" "$2"; }

# The commit in the site's own header. Asked three times, so one lost answer isn't "down".
site_commit() {
  local got
  for _ in 1 2 3; do
    got=$(curl -sS -o /dev/null -D - --max-time 10 "https://$HOST/" 2>/dev/null | tr -d '\r' | sed -n 's/^x-roomlock-commit: //Ip') || true
    if is_sha "$got"; then
      echo "$got"
      return 0
    fi
    sleep 2
  done
  return 1
}

# One line "<context> <time> <sha>" for each production status. Only a commit with a version
# tag was ever released, and GitHub has no list of a repository's statuses.
production_statuses() {
  local tags tag sha shas=""
  tags=$(git for-each-ref --format='%(refname)' 'refs/tags/v*') || return 1
  for tag in $tags; do shas+="$(git rev-parse "$tag^{commit}")"$'\n' || return 1; done
  for sha in $(sort -u <<<"$shas"); do
    gh api "repos/$REPO/commits/$sha/statuses?per_page=100" |
      jq -r --arg sha "$sha" '.[] | select((.context | startswith("production/")) and .state == "success") | "\(.context) \(.created_at) \($sha)"' || return 1
  done
}

# Prints "<live> <schema>", each a commit or `none`: the version that serves, and the newest
# one that was to migrate the database. After a rollback, the second is newer than the first.
# Fails when GitHub doesn't answer, because "nothing is live" would skip the checks.
production_state() {
  local statuses live schemas schema=none
  statuses=$(production_statuses) || return 1
  live=$(site_commit) || live=$(awk '$1 == "production/live" {print $2, $3}' <<<"$statuses" | sort | tail -1 | cut -d' ' -f2)
  schemas="$live $(awk '$1 == "production/schema" {print $3}' <<<"$statuses" | xargs)"
  if [ "$schemas" != " " ]; then
    # shellcheck disable=SC2086 # one argument for each commit; the newest is printed first
    schema=$(git rev-list --topo-order -1 $schemas) || return 1
  fi
  echo "${live:-none} $schema"
}

# set_status <context> <sha>
set_status() {
  gh api "repos/$REPO/statuses/$2" -f state=success -f context="$1" \
    -f description="Set by the release workflow (spec 017)" >/dev/null
}

#!/usr/bin/env bash
# Checks what a release does before anything is deployed (spec 017 R7, R8, R10): the checks,
# on a small repository with a fake GitHub and a fake site, and the older version's tests, on
# this repository with migrations made up for it. The deploy itself is in test-cluster.sh.
# Also the check from outside (R17), which GitHub runs too, on another fake site.
#
#   deploy/test-release.sh    about 5 minutes
#
# Needs Go, jq, psql, the full git history, and TEST_DATABASE_URL and TEST_REDIS_ADDR, as the
# Go tests do. It creates its own databases there and drops them.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
: "${TEST_DATABASE_URL:?}" "${TEST_REDIS_ADDR:?}"
work=$(mktemp -d)
failed=0
real_path=$PATH
repo=repos/artaro/roomlock
unset GITHUB_REPOSITORY GITHUB_STEP_SUMMARY
trap 'rm -rf "${work:?}"' EXIT
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com

# check "<id: title>" <command...>: runs the command, prints PASS or FAIL.
check() {
  local title=$1 out
  shift
  if out=$("$@" 2>&1); then
    printf 'PASS  %s (%s s)\n' "$title" "$SECONDS"
  else
    printf 'FAIL  %s\n%s\n' "$title" "$(printf '%s' "$out" | tail -40 | sed 's/^/      /')"
    failed=$((failed + 1))
  fi
}

# --- a small repository, a fake GitHub and a fake site ----------------------------

export FAKE_GH=$work/github
mkdir -p "$work/bin" "$FAKE_GH/$repo"
# The site answers with the commit in $work/live, or not at all when that is empty.
cat >"$work/bin/curl" <<EOC
#!/bin/sh
[ -s "$work/live" ] && printf 'HTTP/2 200\r\nx-roomlock-commit: %s\r\n\r\n' "\$(cat "$work/live")"
EOC
printf '#!/bin/sh\n' >"$work/bin/sleep" # no waiting for a site that is down
chmod +x "$work/bin/curl" "$work/bin/sleep"

put() { # <path>: the answer of the fake GitHub, from stdin
  mkdir -p "$(dirname "$FAKE_GH/$1")"
  cat >"$FAKE_GH/$1.json"
}
status() { # <sha> <context> <time>
  printf '[{"context": "%s", "state": "success", "created_at": "%s"}]' "$2" "$3" | put "$repo/commits/$1/statuses"
}
run_number=0 runs=""
# ci_run <sha> <event> <branch> <result of "Check the environment" in each attempt...>
ci_run() {
  local sha=$1 event=$2 branch=$3 jobs="" result
  shift 3
  run_number=$((run_number + 1))
  for result in "$@"; do
    # The job itself is green every time, as it is when a deploy was skipped.
    jobs+="${jobs:+,}{\"name\": \"Deploy to staging\", \"conclusion\": \"success\", \"steps\": [{\"name\": \"Deploy (spec 007 section 6.5)\", \"conclusion\": \"success\"}, {\"name\": \"Check the environment (spec 007 section 6.8)\", \"conclusion\": \"$result\"}]}"
  done
  echo "{\"jobs\": [{\"name\": \"Web\", \"steps\": []}]} {\"jobs\": [$jobs]}" | put "$repo/actions/runs/$run_number/jobs" # two pages
  runs+="${runs:+,}{\"id\": $run_number, \"head_sha\": \"$sha\", \"event\": \"$event\", \"head_branch\": \"$branch\"}"
  # Every run, whatever the query: the script must not count on GitHub's filter alone.
  echo "{\"workflow_runs\": [$runs]}" | put "$repo/actions/workflows/ci.yml/runs"
}

small=$work/small
commit() { # <version tag>: an empty commit with that tag; prints its SHA
  git -C "$small" commit -q --allow-empty -m "$1" && git -C "$small" tag "$1" && git -C "$small" rev-parse HEAD
}
{
  git init -q -b main "$small"
  first=$(commit v1.0.0)
  second=$(commit v1.1.0)
  live=$(commit v1.2.0)
  untested=$(commit v1.3.0)
  skipped=$(commit v1.4.0)
  newest=$(commit v1.5.0)
  # A commit that isn't on main, and changes the workflow and its checks.
  git -C "$small" checkout -q -b other
  mkdir -p "$small/deploy" "$small/.github/workflows"
  echo 'exit 0' >"$small/deploy/release-checks.sh"
  echo 'on: push' >"$small/.github/workflows/release.yml"
  git -C "$small" add -A && git -C "$small" commit -qm other && git -C "$small" tag v9.0.0
  git -C "$small" tag vnext main && git -C "$small" tag v01.2.3 main
  git -C "$small" checkout -q main
} || exit 1
ci_run "$second" push main success
ci_run "$live" push main success failure # a second attempt failed; the first counts
ci_run "$untested" push main failure
ci_run "$untested" pull_request main success
ci_run "$untested" push other success
ci_run "$skipped" push main skipped
ci_run "$newest" push main skipped success

# answers <exit code> <text> <tag> pushed|by-hand: what release-checks.sh says.
answers() {
  local out code
  : >"$work/output"
  out=$(cd "$small" && GITHUB_OUTPUT=$work/output PATH=$here/fake-gh:$work/bin:$real_path "$here/release-checks.sh" "$3" "$4" 2>&1)
  code=$?
  if [ "$code" != "$1" ] || [[ "$out" != *"$2"* ]]; then
    printf '%s %s: exit %s, want %s and "%s":\n%s\n' "$3" "$4" "$code" "$1" "$2" "$out"
    bad=1
  elif [ "$code" != 0 ] && [ -s "$work/output" ]; then
    echo "$3 $4: refused, but the workflow got: $(cat "$work/output")"
    bad=1
  fi
}
# tests <older> <newer>: what the last answers() sent to old-tests.sh.
tests() {
  local got
  got=$(sed -n 's/^older=//p; s/^newer=//p' "$work/output" | xargs)
  [ "$got" = "$1 $2" ] || { echo "tests '$got', want '$1 $2'"; bad=1; }
}
state_is() { grep -qx "state=$1" "$work/output" || { echo "want state=$1, got: $(cat "$work/output")"; bad=1; }; }

refused_tags() {
  local bad=0 tag ci=$here/../.github/workflows/ci.yml
  # The names that the script looks for are the ones in CI's workflow.
  grep -qx '    name: Deploy to staging' "$ci" && grep -q '^      - name: Check the environment' "$ci" ||
    { echo "ci.yml's job or step has another name"; bad=1; }

  echo "$live" >"$work/live"
  # Each check alone, then two at once: the first in R7's order is the reason.
  for tag in "" v1.2 v1.2.3-rc1 v1.2.3.4 v01.2.3 v1.02.3 vnext v1.5.0/x V1.5.0 $'v1.5.0\nv1.5.0'; do
    answers 1 "must be vX.Y.Z" "$tag" pushed
  done
  answers 1 "there is no tag" v7.7.7 by-hand
  answers 1 "is not on main" v9.0.0 pushed # nor on staging
  answers 1 "not deployed to staging and checked" v1.3.0 pushed
  answers 1 "not deployed to staging and checked" v1.4.0 pushed
  answers 1 "doesn't contain the live" v1.1.0 pushed
  answers 1 "not deployed to staging and checked" v1.0.0 pushed # nor does it contain live

  # What is allowed: a release, a rollback by hand, and the live version again.
  answers 0 "**release**" v1.5.0 pushed
  tests "$live" "$newest"
  state_is "$live $live"
  answers 0 "**release**" v1.5.0 by-hand
  answers 0 "**rollback**" v1.1.0 by-hand
  tests "$second" "$live"
  answers 1 "not deployed to staging and checked" v1.0.0 by-hand
  answers 0 "**release**" v1.2.0 pushed
  tests none none

  # A newer version migrated the database, and then the site went back.
  status "$newest" production/schema 2026-01-01T00:00:00Z
  answers 0 "**rollback**" v1.1.0 by-hand
  tests "$second" "$newest"
  answers 0 "**release**" v1.2.0 by-hand
  tests "$live" "$newest"
  state_is "$live $newest"

  # The site is down: the newest status says what is live, not the newest version.
  : >"$work/live"
  status "$newest" production/live 2026-01-01T00:00:00Z
  status "$live" production/live 2026-01-02T00:00:00Z
  answers 0 "live: \`$live\`" v1.5.0 pushed
  # Nothing was ever released.
  mv "$FAKE_GH/$repo/commits" "$work/commits"
  answers 0 "live: \`none\`" v1.5.0 pushed
  tests none none
  state_is "none none"
  # GitHub doesn't answer: that must not look like a first release.
  : >"$FAKE_GH/down"
  answers 1 "GitHub didn't answer" v1.5.0 pushed
  mv "$FAKE_GH/down" "$work/down"
  echo 'not JSON' | put "$repo/commits/$first/statuses"
  answers 1 "GitHub didn't answer what production runs" v1.5.0 pushed
  return $bad
}
check "017 R7: refused tags" refused_tags

# --- R8: verify.sh notices each setting that changed ------------------------------

# settings <jq program for the environment> <for its branches> <for the tag rule>
settings() {
  jq -n '{can_admins_bypass: false, protection_rules: [{type: "branch_policy"}, {type: "required_reviewers", reviewers: [{type: "User", reviewer: {login: "artaro"}}]}]}' |
    jq "$1" | put "$repo/environments/production"
  jq -n '{branch_policies: [{type: "branch", name: "main"}]}' | jq "$2" | put "$repo/environments/production/deployment-branch-policies"
  echo '[{"id": 1, "target": "branch", "enforcement": "active"}, {"id": 2, "target": "tag", "enforcement": "active"}]' | put "$repo/rulesets"
  jq -n '{conditions: {ref_name: {include: ["refs/tags/v*"], exclude: []}}, rules: [{type: "deletion"}, {type: "update"}]}' | jq "$3" | put "$repo/rulesets/2"
}
verify_github() { PATH=$here/fake-gh:$real_path "$here/verify.sh" production github; }

settings_noticed() {
  local bad=0 change env branches rule
  settings . . . && verify_github || { echo "the right settings are refused"; bad=1; }
  while IFS='~' read -r change env branches rule; do
    settings "$env" "$branches" "$rule"
    if verify_github >/dev/null; then echo "not noticed: $change"; bad=1; fi
  done <<'EOS'
administrators may bypass~.can_admins_bypass = true~.~.
nobody has to approve~.protection_rules |= .[:1]~.~.
someone else may approve too~.protection_rules[1].reviewers += [{reviewer: {login: "x"}}]~.~.
every branch may ask~.~.branch_policies = []~.
a second branch may ask~.~.branch_policies += [{type: "branch", name: "claude/*"}]~.
a tag called main may ask~.~.branch_policies[0].type = "tag"~.
tags may be deleted~.~.~.rules |= .[1:]
tags may be moved~.~.~.rules |= .[:1]
the rule is for other tags~.~.~.conditions.ref_name.include = ["refs/tags/x*"]
some tags are left out~.~.~.conditions.ref_name.exclude = ["refs/tags/v0*"]
someone may bypass the rule~.~.~.bypass_actors = [{actor_type: "RepositoryRole"}]
EOS
  settings . . .
  echo '[{"id": 2, "target": "tag", "enforcement": "disabled"}]' | put "$repo/rulesets"
  if verify_github >/dev/null; then echo "not noticed: the rule is off"; bad=1; fi
  settings . . .
  mv "$FAKE_GH/$repo/environments/production.json" "$work/production.json"
  if verify_github >/dev/null; then echo "not noticed: there is no environment"; bad=1; fi
  return $bad
}
check "017 R8: a changed setting is noticed" settings_noticed

# --- R17: the check from outside --------------------------------------------------

outside=$work/outside
mkdir -p "$outside/bin"
# This site fails as many requests for the page in $outside/page as $outside/failures says.
# Its certificate is valid for as many days as the test asks for.
cat >"$outside/bin/curl" <<EOC
#!/usr/bin/env bash
case "\${!#}" in
  */search*) page=search body='<a href="/hotels/7?guests=2">' ;;
  */hotels/7*) page=hotel body='Up to 2 guests' ;;
  *) page=home body=home ;;
esac
left=\$(cat "$outside/failures")
if [ "\$page" = "\$(cat "$outside/page")" ] && [ "\$left" -gt 0 ]; then
  echo \$((left - 1)) >"$outside/failures"
  echo "curl: (22) The requested URL returned error: 502" >&2
  exit 22
fi
echo "\$body"
EOC
printf '#!/bin/sh\n[ "$1" != x509 ] || cat "%s"\n' "$outside/enddate" >"$outside/bin/openssl"
printf '#!/bin/sh\necho "$1" >>"%s"\n' "$outside/slept" >"$outside/bin/sleep"
chmod +x "$outside"/bin/*
# outside <page> <failures> <days of the certificate>: runs the check on such a site.
outside_check() {
  echo "$1" >"$outside/page"
  echo "$2" >"$outside/failures"
  : >"$outside/slept"
  # An hour more, because the days that are left are rounded down.
  LC_ALL=C date -u -d "+$3 days +1 hour" "+notAfter=%b %e %T %Y GMT" >"$outside/enddate"
  PATH=$outside/bin:$real_path "$here/verify.sh" production outside
}

outside_noticed() {
  local bad=0 page
  for page in home search hotel; do
    outside_check "$page" 0 14 || { echo "a site that works is reported"; bad=1; }
    [ ! -s "$outside/slept" ] || { echo "it tried again without a reason"; bad=1; }
    outside_check "$page" 1 14 && outside_check "$page" 2 14 || { echo "$page: one or two lost answers are reported"; bad=1; }
    if outside_check "$page" 99 14; then echo "$page: a page that is down isn't noticed"; bad=1; fi
    # Three tries, and the waits between them leave time for the answers.
    [ "$(xargs <"$outside/slept")" = "50 50" ] || { echo "$page: it waited $(xargs <"$outside/slept") s"; bad=1; }
  done
  if outside_check none 0 13; then echo "a certificate with 13 days isn't noticed"; bad=1; fi
  return $bad
}
check "017 R17: outside check" outside_noticed

# --- R10 --------------------------------------------------------------------------

clone=$work/clone
head=$(git -C "$here" rev-parse HEAD) || exit 1
git clone -q --shared "$here/.." "$clone" && git -C "$clone" checkout -q --detach "$head" || exit 1

# newer <name> <sql>: a version after this one, with that migration; prints its SHA.
newer() {
  git -C "$clone" checkout -q --detach "$head" &&
    echo "$2" >"$clone/api/migrations/999999_$1.up.sql" &&
    git -C "$clone" add -A && git -C "$clone" commit -qm "$1" && git -C "$clone" rev-parse HEAD
}

# old_tests <name> <older> <newer>: old-tests.sh on a database of its own; its output is in
# $work/<name>.log.
old_tests() {
  local code
  psql -q "$TEST_DATABASE_URL" -c "CREATE DATABASE release_$1" || return 1
  (cd "$clone" && TEST_DATABASE_URL=$(sed -E "s|/[^/?]*(\?.*)?$|/release_$1\1|" <<<"$TEST_DATABASE_URL") "$here/old-tests.sh" "$2" "$3") >"$work/$1.log" 2>&1
  code=$?
  psql -q "$TEST_DATABASE_URL" -c "DROP DATABASE release_$1 WITH (FORCE)" || return 1
  return $code
}

# breaks <name> <sql> <error> <package>: the tests of that package fail with that error.
breaks() {
  local sha
  sha=$(newer "$1" "$2") || return 1
  if old_tests "$1" "$head" "$sha"; then echo "$1: the tests passed"; return 1; fi
  grep -qF "$3" "$work/$1.log" && grep -q "^FAIL.*$4" "$work/$1.log" && return 0
  echo "$1: failed for another reason:"
  tail -20 "$work/$1.log"
  return 1
}

old_code_new_schema() {
  local bad=0 file sha
  # The newest migration of this repository, with the version just before it.
  file=$(cd "$here/.." && printf '%s\n' api/migrations/*.up.sql | tail -1)
  sha=$(git -C "$clone" log -1 --format=%H --diff-filter=A "$head" -- "$file")
  old_tests real "$sha^" "$head" || { echo "$file: the version before it fails:"; tail -20 "$work/real.log"; bad=1; }
  grep -qE "^ok .*/internal/booking" "$work/real.log" || { echo "the tests didn't run"; bad=1; }
  sha=$(newer nullable "ALTER TABLE hotels ADD COLUMN test_note TEXT;") || return 1
  old_tests nullable "$head" "$sha" || { echo "a new column that may be null:"; tail -20 "$work/nullable.log"; bad=1; }

  breaks not_null "ALTER TABLE bookings ADD COLUMN test_code TEXT NOT NULL;" 'null value in column "test_code"' internal/booking || bad=1
  breaks dropped "ALTER TABLE hotels DROP COLUMN stars;" '"stars"' internal/hotel || bad=1
  # cmd/api's tests make their own databases, so only TEST_MIGRATIONS_DIR shows them this.
  breaks renamed "ALTER TABLE inventory RENAME COLUMN held TO on_hold;" '"held"' cmd/api || bad=1

  # Without a database, Go's tests skip themselves; the release must stop instead.
  if (cd "$clone" && env -u TEST_DATABASE_URL "$here/old-tests.sh" "$head" "$sha") >/dev/null 2>&1; then echo "it passes without a database"; bad=1; fi
  if (cd "$clone" && "$here/old-tests.sh" "" "") >/dev/null 2>&1; then echo "it passes without versions"; bad=1; fi
  return $bad
}
check "017 R10: old code, new schema" old_code_new_schema

echo "$failed check(s) failed"
exit "$failed"

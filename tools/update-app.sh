#!/bin/bash

# Script: update-app.sh
# Description: Opens a pull request that bumps a Helm chart's appVersion in the
#              deployments repo, waits for its required checks, merges it, and
#              confirms the bump reached main before reporting success.
# Usage: update-app.sh <chart_file_path> <version_number> <project_name>
#        update-app.sh --verify-only
#   --verify-only mints a token and reads the deployments repo and its pull
#   requests with it, then exits. CI runs it before anything is tagged so a bad
#   key, a missing installation or missing permissions fail the release early.
#
# Auth (one of):
#   RELEASE_APP_ID + RELEASE_APP_PRIVATE_KEY
#                      Release GitHub App credentials. A fresh installation
#                      token scoped to the deployments repo (contents:write,
#                      pull_requests:write) is minted on every run, so a long
#                      multi-image build can never outlive it. The script
#                      copies the credentials into shell variables and unsets
#                      the environment variables before running any child,
#                      but the CI step's environment is visible to the whole
#                      nx process tree, so the build-image targets drop both
#                      (env -u) before running docker. Preferred in CI.
#   DEPLOYMENTS_TOKEN  A pre-minted token with the same access (escape hatch
#                      for local runs and dry runs). Takes precedence if set.
#   Never GITHUB_TOKEN: the org forbids Actions from creating pull requests,
#   and a pull request opened with it triggers no checks, so it could never
#   merge.
# Optional env:
#   DEPLOYMENTS_REPO   Target repo slug.  Default: dotablaze-tech/deployments
#   DEPLOYMENTS_HOST   Git host.          Default: github.com
#   UPDATE_APP_DRY_RUN Set to 1 to read the chart, show the change and stop
#                      before creating any branch, commit or pull request.
#   UPDATE_APP_CHECKS_TIMEOUT
#                      Seconds to wait for the required checks. Default: 900.
#   UPDATE_APP_VERIFY_TIMEOUT
#                      Seconds to wait for the bump to land on main before
#                      failing. Default: 600. Set to 0 to skip the check.
#   UPDATE_APP_POLL_INTERVAL
#                      Seconds between polls, at least 1. Default: 15.
#
# Requires gh, jq, curl and openssl. Every mutation goes through the API rather than a clone:
# the commit is then created server-side, signed by GitHub, which the
# deployments repo's signature check requires.

set -euo pipefail

deployments_repo="${DEPLOYMENTS_REPO:-dotablaze-tech/deployments}"
deployments_host="${DEPLOYMENTS_HOST:-github.com}"

require_tools() {
  local tool
  for tool in gh jq base64 curl openssl; do
    command -v "${tool}" >/dev/null 2>&1 || {
      echo "Error: ${tool} is required but was not found on PATH." >&2
      exit 1
    }
  done
}

base64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }

pause() { sleep "${UPDATE_APP_POLL_INTERVAL:-15}"; }

mask() {
  if [ -n "${GITHUB_ACTIONS:-}" ]; then
    echo "::add-mask::${1}"
  fi
}

# Call the GitHub API as the App. The JWT travels on stdin (curl -H @-), never
# in argv where `ps` could show it. Sets api_status and api_body.
api_status=""
api_body=""
app_api() {
  local jwt="${1}" method="${2}" url="${3}" data="${4:-}"
  local out
  out=$(mktemp)
  if [ -n "${data}" ]; then
    api_status=$(printf 'Authorization: Bearer %s\nAccept: application/vnd.github+json\n' "${jwt}" \
      | curl -sS -o "${out}" -w '%{http_code}' -X "${method}" -H @- -d "${data}" "${url}") || api_status=000
  else
    api_status=$(printf 'Authorization: Bearer %s\nAccept: application/vnd.github+json\n' "${jwt}" \
      | curl -sS -o "${out}" -w '%{http_code}' -X "${method}" -H @- "${url}") || api_status=000
  fi
  api_body=$(cat "${out}")
  rm -f "${out}"
}

api_error() {
  local message
  message=$(printf '%s' "${api_body}" | jq -r '.message // empty' 2>/dev/null) || true
  echo "HTTP ${api_status}${message:+: ${message}}"
}

# Mint a short-lived installation token scoped to ${deployments_repo} from the
# App credentials into minted_token. It sets a global instead of printing so
# the masking lines reach the runner rather than a command substitution.
minted_token=""
mint_installation_token() {
  local app_id="${1}" private_key="${2}" repo="${3}"
  local api_url="${GITHUB_API_URL:-https://api.${deployments_host}}"
  local now jwt inst_id

  now=$(date +%s)
  # iat is backdated to tolerate clock skew; exp stays under GitHub's 10 minute cap.
  jwt="$(printf '%s' '{"alg":"RS256","typ":"JWT"}' | base64url).$(printf '{"iat":%s,"exp":%s,"iss":"%s"}' "$((now - 60))" "$((now + 540))" "${app_id}" | base64url)"
  jwt="${jwt}.$(printf '%s' "${jwt}" | openssl dgst -sha256 -sign <(printf '%s' "${private_key}") -binary | base64url)"
  mask "${jwt}"

  app_api "${jwt}" GET "${api_url}/repos/${repo}/installation"
  if [ "${api_status}" != "200" ]; then
    echo "Error: could not look up the App installation for ${repo}: $(api_error). Check RELEASE_APP_ID, the private key and that the release App is installed on the repo." >&2
    return 1
  fi
  inst_id=$(printf '%s' "${api_body}" | jq -r '.id // empty')
  [ -n "${inst_id}" ] || { echo "Error: the installation lookup for ${repo} returned no id." >&2; return 1; }

  app_api "${jwt}" POST "${api_url}/app/installations/${inst_id}/access_tokens" \
    "{\"repositories\":[\"${repo#*/}\"],\"permissions\":{\"contents\":\"write\",\"pull_requests\":\"write\"}}"
  if [ "${api_status}" != "201" ]; then
    echo "Error: failed to mint an installation token for ${repo}: $(api_error)." >&2
    return 1
  fi
  minted_token=$(printf '%s' "${api_body}" | jq -r '.token // empty')
  [ -n "${minted_token}" ] || { echo "Error: the token response for ${repo} held no token." >&2; return 1; }
  mask "${minted_token}"
}

# Set once the pull request exists so every failure after that can point at it.
pr_url=""
run_args=""
# SHA of the commit the contents API created; the pull request's head must
# match it before its checks mean anything.
head_sha=""

rerun_hint() {
  # shellcheck disable=SC2016 # the command substitution is meant to be copied verbatim
  echo 'DEPLOYMENTS_TOKEN="$(gh auth token)" bash tools/update-app.sh '"${run_args}"
}

# Report a failure with the way out: the bump is not deployed until its pull
# request merges, and the image is already published by then.
fail_with_recovery() {
  echo "Error: ${1}" >&2
  if [ -n "${pr_url}" ]; then
    echo "       Pull request: ${pr_url}" >&2
    echo "       Recover: merge ${pr_url} by hand once its required checks are green, or rerun locally: $(rerun_hint)" >&2
  else
    echo "       Recover: no pull request exists yet. Rerun locally: $(rerun_hint)" >&2
  fi
  return 1
}

# Block until every required status check context has reported on the pull
# request and passed.
#
# The contexts come from the branch's ruleset, not from the pull request:
# `gh pr checks --required` lists only the checks registered so far, so an early
# poll can see one check pass and call that done while the other six have not
# started. A context that has not appeared yet counts as not ready, and the
# lookup failing counts as an error rather than as "nothing is required".
wait_for_checks() {
  local branch="${1}" project_name="${2}"
  local timeout interval waited required checks states total passed pending failed

  required=$(gh api "repos/${deployments_repo}/rules/branches/main" \
    --jq '[.[] | select(.type == "required_status_checks") | .parameters.required_status_checks[].context] | unique' 2>/dev/null) || true
  total=$(printf '%s' "${required:-[]}" | jq 'length' 2>/dev/null || echo 0)
  if [ "${total}" -eq 0 ]; then
    fail_with_recovery "could not read the required status checks of ${deployments_repo} main; refusing to merge unverified."
    return 1
  fi

  timeout="${UPDATE_APP_CHECKS_TIMEOUT:-900}"
  interval="${UPDATE_APP_POLL_INTERVAL:-15}"
  waited=0
  passed=0; pending="${total}"; failed=0

  while [ "${waited}" -lt "${timeout}" ]; do
    # A transient gh failure must read as "not ready yet": the timeout bounds it.
    checks=$(gh pr checks "${branch}" -R "${deployments_repo}" --json name,bucket 2>/dev/null) || true
    checks=${checks:-[]}
    # "cancel" counts as a failure: nobody knows whether the change is good.
    # "skipping" counts as a pass. A context with no check yet is "missing".
    states=$(jq -c -n --argjson req "${required}" --argjson checks "${checks}" '
      [ $req[] as $r
        | ($checks | map(select(.name == $r))) as $m
        | if ($m | length) == 0 then "missing"
          elif any($m[]; .bucket == "fail" or .bucket == "cancel") then "fail"
          elif any($m[]; .bucket == "pending") then "pending"
          else "pass" end ]' 2>/dev/null) || true
    if [ -n "${states}" ]; then
      passed=$(printf '%s' "${states}" | jq '[.[] | select(. == "pass")] | length')
      failed=$(printf '%s' "${states}" | jq '[.[] | select(. == "fail")] | length')
      pending=$((total - passed - failed))

      if [ "${failed}" -gt 0 ]; then
        gh pr checks "${branch}" -R "${deployments_repo}" >&2 || true
        fail_with_recovery "${failed} of ${total} required checks did not pass on ${branch}; refusing to merge the bump."
        return 1
      fi
      if [ "${passed}" -eq "${total}" ]; then
        echo "[${project_name}]: all ${total} required checks passed on ${branch} after ${waited}s."
        return 0
      fi
    fi

    pause
    waited=$((waited + interval))
  done

  fail_with_recovery "required checks on ${branch} did not all pass within ${timeout}s (${passed} of ${total} passed, ${pending} not finished)."
  return 1
}

# Block until the pull request's head is the commit this run pushed. Checks
# read before then belong to the previous head (a rerun reuses the branch), and
# a green result on a stale head would green-light the wrong commit.
wait_for_head() {
  local branch="${1}" project_name="${2}"
  local timeout=120 waited=0 interval="${UPDATE_APP_POLL_INTERVAL:-15}" head

  while [ "${waited}" -lt "${timeout}" ]; do
    head=$(gh pr view "${branch}" -R "${deployments_repo}" --json headRefOid --jq .headRefOid 2>/dev/null) || true
    if [ "${head}" = "${head_sha}" ]; then
      return 0
    fi
    pause
    waited=$((waited + interval))
  done

  fail_with_recovery "the head of ${branch} is '${head:-unknown}', not ${head_sha}, after ${timeout}s; not reading checks of a stale commit."
  exit 1
}

# Wait for the checks, then merge the pull request ourselves.
#
# Auto-merge is avoided on purpose: it needs the repository setting enabled and
# leaves the release reporting success while the bump may never land. Merging
# explicitly makes the outcome known here. The retries cover a rebase losing a
# race against another project's bump landing first; they are generous because
# the three projects can release in one run and each bump rebases onto the last.
merge_pr() {
  local branch="${1}" project_name="${2}"
  local attempt attempts state

  wait_for_head "${branch}" "${project_name}"
  wait_for_checks "${branch}" "${project_name}"

  attempts=8
  attempt=1
  while [ "${attempt}" -le "${attempts}" ]; do
    # A merge call can fail on the client after the server has merged, so a
    # merged pull request is success whatever the last attempt reported.
    state=$(gh pr view "${branch}" -R "${deployments_repo}" --json state --jq .state 2>/dev/null) || true
    if [ "${state}" = "MERGED" ]; then
      echo "[${project_name}]: ${branch} is merged."
      return 0
    fi
    if gh pr merge -R "${deployments_repo}" "${branch}" --rebase --delete-branch --match-head-commit "${head_sha}"; then
      echo "[${project_name}]: merged ${branch}."
      return 0
    fi
    echo "[${project_name}]: merge attempt ${attempt}/${attempts} failed; retrying." >&2
    attempt=$((attempt + 1))
    pause
  done

  state=$(gh pr view "${branch}" -R "${deployments_repo}" --json state --jq .state 2>/dev/null) || true
  if [ "${state}" = "MERGED" ]; then
    echo "[${project_name}]: ${branch} is merged."
    return 0
  fi
  fail_with_recovery "could not merge ${branch} after ${attempts} attempts."
  return 1
}

# Block until the bump is actually on main, or fail.
#
# A successful merge call is not proof the chart moved, and a release whose
# bump never lands is otherwise indistinguishable from one that shipped,
# because every job upstream has already reported success. Set
# UPDATE_APP_VERIFY_TIMEOUT=0 to skip the wait.
verify_landed() {
  local file_path="${1}" new_version="${2}" project_name="${3}" branch="${4}"
  local timeout interval waited landed

  timeout="${UPDATE_APP_VERIFY_TIMEOUT:-600}"
  if [ "${timeout}" -eq 0 ]; then
    echo "[${project_name}]: verification disabled; not confirming ${new_version} reached main."
    return 0
  fi

  interval="${UPDATE_APP_POLL_INTERVAL:-15}"
  waited=0
  while [ "${waited}" -lt "${timeout}" ]; do
    landed=$(gh api "repos/${deployments_repo}/contents/${file_path}?ref=main" --jq .content 2>/dev/null \
      | tr -d '\r' | base64 -d 2>/dev/null \
      | sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' | head -1) || true
    if [ "${landed}" = "${new_version}" ]; then
      echo "[${project_name}]: confirmed ${file_path} on main is ${new_version} after ${waited}s."
      return 0
    fi
    pause
    waited=$((waited + interval))
  done

  fail_with_recovery "${file_path} on main is still '${landed:-unknown}', not ${new_version}, after ${timeout}s. The image was published but nothing deploys it."
  return 1
}

# Point the branch at the current main tip, creating it if absent. Rebuilding
# rather than appending keeps a rerun idempotent and the diff a single commit.
reset_branch_to_main() {
  local branch="${1}" main_sha="${2}"

  if gh api "repos/${deployments_repo}/git/ref/heads/${branch}" >/dev/null 2>&1; then
    gh api -X PATCH "repos/${deployments_repo}/git/refs/heads/${branch}" \
      -f sha="${main_sha}" -F force=true >/dev/null
  else
    gh api -X POST "repos/${deployments_repo}/git/refs" \
      -f ref="refs/heads/${branch}" -f sha="${main_sha}" >/dev/null
  fi
}

update_file() {
  local file_path="${1}" new_version="${2}" project_name="${3}"
  local main_sha branch payload current file_sha before after removed added delta open_prs

  main_sha=$(gh api "repos/${deployments_repo}/git/ref/heads/main" --jq .object.sha)
  # The deployments ruleset only accepts branches with a conventional prefix.
  branch="chore/${project_name}-appversion-${new_version}"

  payload=$(gh api "repos/${deployments_repo}/contents/${file_path}?ref=${main_sha}")
  # jq builds that open stdout in text mode terminate lines with CRLF; the stray
  # CR corrupts the blob sha and makes base64 reject the content outright.
  file_sha=$(printf '%s' "${payload}" | jq -r .sha | tr -d '\r')
  before=$(mktemp); after=$(mktemp)
  trap 'rm -f "${before}" "${after}"' RETURN
  printf '%s' "${payload}" | jq -r .content | tr -d '\r' | base64 -d > "${before}"

  # Fail loudly if the line is absent: otherwise sed is a no-op and the
  # misleading failure surfaces later as an empty commit.
  if ! grep -q '^appVersion:' "${before}"; then
    echo "Error: no 'appVersion:' line found in ${file_path}." >&2
    exit 1
  fi

  current=$(sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "${before}" | head -1)
  if [ "${current}" = "${new_version}" ]; then
    echo "[${project_name}]: ${file_path} already pins ${new_version}; nothing to do."
    return 0
  fi

  # The version goes in through the environment, so no value can be read as
  # program text or as an awk escape sequence.
  NEW_VERSION="${new_version}" awk '
    !done && /^appVersion:/ { print "appVersion: \"" ENVIRON["NEW_VERSION"] "\""; done = 1; next }
    { print }
  ' "${before}" > "${after}"

  # Guard the blast radius of the edit: exactly one line removed and one added,
  # both appVersion lines. Anything else means the chart's shape changed and
  # this script should not be writing to it.
  delta=$(diff "${before}" "${after}" || true)
  removed=$(printf '%s\n' "${delta}" | grep -c '^<' || true)
  added=$(printf '%s\n' "${delta}" | grep -c '^>' || true)
  if [ "${removed}" -ne 1 ] || [ "${added}" -ne 1 ] \
    || ! printf '%s\n' "${delta}" | grep -q '^< appVersion:' \
    || ! printf '%s\n' "${delta}" | grep -q '^> appVersion: "'; then
    echo "Error: expected exactly one appVersion line replaced in ${file_path}, got ${removed} removed and ${added} added." >&2
    exit 1
  fi

  if [ "${UPDATE_APP_DRY_RUN:-0}" = "1" ]; then
    echo "[${project_name}]: dry run, would open ${branch} against ${deployments_repo}:"
    diff "${before}" "${after}" || true
    return 0
  fi

  reset_branch_to_main "${branch}" "${main_sha}"

  # Commit through the contents API so GitHub creates and signs the commit.
  head_sha=$(gh api -X PUT "repos/${deployments_repo}/contents/${file_path}" \
    -f message="chore(${project_name}): update app version to version ${new_version}" \
    -f branch="${branch}" \
    -f sha="${file_sha}" \
    -f content="$(base64 -w0 "${after}")" --jq .commit.sha)
  if ! [[ "${head_sha}" =~ ^[0-9a-f]{40}$ ]]; then
    fail_with_recovery "the contents API returned no commit sha for ${branch}."
    return 1
  fi

  open_prs=$(gh pr list -R "${deployments_repo}" --head "${branch}" --state open --json number --jq length)
  if [ "${open_prs}" -gt 0 ]; then
    echo "[${project_name}]: pull request already open for ${branch}; branch updated in place."
  else
    gh pr create -R "${deployments_repo}" --base main --head "${branch}" \
      --title "chore(${project_name}): update app version to version ${new_version}" \
      --body "Automated appVersion bump opened by the apps release pipeline.

| | |
|---|---|
| Chart | \`${file_path}\` |
| appVersion | \`${current}\` -> \`${new_version}\` |

This pull request changes **only** the \`appVersion\` line in \`${file_path}\`.
Merging it causes ArgoCD to sync the non environment to the new version." >/dev/null \
      || { fail_with_recovery "could not open a pull request for ${branch}: the branch holds the bump but no pull request exists."; return 1; }
  fi
  pr_url=$(gh pr list -R "${deployments_repo}" --head "${branch}" --state open --json url --jq '.[0].url // empty') || true
  echo "[${project_name}]: pull request ${pr_url:-for ${branch}}"

  merge_pr "${branch}" "${project_name}"

  echo "[${project_name}]: appVersion in ${file_path} set to ${new_version} via pull request on ${branch}."
  verify_landed "${file_path}" "${new_version}" "${project_name}" "${branch}"
}

require_tools

# Take the credentials out of the environment before any child runs; only the
# shell variables below keep them.
app_id="${RELEASE_APP_ID:-}"
app_key="${RELEASE_APP_PRIVATE_KEY:-}"
unset RELEASE_APP_ID RELEASE_APP_PRIVATE_KEY

verify_only=0
if [ "${1:-}" = "--verify-only" ]; then
  verify_only=1
elif [ "${#}" -lt 3 ]; then
  echo "Usage: ${0} <file_path> <version_number> <project_name> | --verify-only"
  exit 1
else
  # Everything below ends up in API paths, branch names, commit messages and
  # the awk edit, so reject anything that is not plainly a chart, a project
  # and a version before the first API call.
  if ! [[ "${1}" =~ ^charts/[a-z0-9-]+/Chart\.yaml$ ]]; then
    echo "Error: chart file '${1}' must match charts/<name>/Chart.yaml." >&2
    exit 1
  fi
  if ! [[ "${2}" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
    echo "Error: version '${2}' is not a semantic version." >&2
    exit 1
  fi
  if ! [[ "${3}" =~ ^[a-z0-9-]+$ ]]; then
    echo "Error: project '${3}' must match [a-z0-9-]+." >&2
    exit 1
  fi
  run_args="${1} ${2} ${3}"
fi

if [ -n "${DEPLOYMENTS_TOKEN:-}" ]; then
  deployments_token="${DEPLOYMENTS_TOKEN}"
elif [ -n "${app_id}" ] && [ -n "${app_key}" ]; then
  if ! mint_installation_token "${app_id}" "${app_key}" "${deployments_repo}"; then
    if [ "${verify_only}" -eq 1 ]; then
      exit 1
    fi
    fail_with_recovery "could not mint a deployments token, so no bump was opened and the image is published but not deployed."
    exit 1
  fi
  deployments_token="${minted_token}"
else
  echo "Error: set RELEASE_APP_ID + RELEASE_APP_PRIVATE_KEY (the release GitHub App; never GITHUB_TOKEN) or DEPLOYMENTS_TOKEN." >&2
  exit 1
fi
unset app_key

export GH_TOKEN="${deployments_token}"
export GH_HOST="${deployments_host}"
unset DEPLOYMENTS_TOKEN

if [ "${verify_only}" -eq 1 ]; then
  # A token that mints can still lack the repository or the permission, so
  # read the repo and its pull requests before declaring the credentials good.
  gh api "repos/${deployments_repo}" --jq .full_name >/dev/null \
    || { echo "Error: the token cannot read ${deployments_repo}." >&2; exit 1; }
  gh api "repos/${deployments_repo}/pulls?per_page=1" >/dev/null \
    || { echo "Error: the token cannot read pull requests on ${deployments_repo}." >&2; exit 1; }
  echo "Release App credentials verified for ${deployments_repo}."
  exit 0
fi

update_file "${1}" "${2}" "${3}"

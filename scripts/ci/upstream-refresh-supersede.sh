#!/usr/bin/env -S BASH_ENV= ENV= bash
# Decide which open upstream-refresh PRs a new candidate supersedes.
#
# Usage: upstream-refresh-supersede.sh classify OUT_DIR
#        upstream-refresh-supersede.sh decide CANDIDATE_ROOT OUT_DIR PROVIDER_LOG TOOLCHAIN_LOG
#        upstream-refresh-supersede.sh status KIND NUMBER
#        upstream-refresh-supersede.sh branch KIND NUMBER
#
# This script only reads GitHub. The publish script closes a superseded PR
# with the App token, after it opens the new PR, and then deletes its branch
# when branch allows it. See docs/github-workflows.md.
#
# classify lists the open refresh PRs of each kind with GH_TOKEN. A PR of a
# kind that a person stopped, or that the App did not open, blocks a new
# candidate of that kind: it writes "<kind>=<url>" to GITHUB_OUTPUT, as before.
# Otherwise it writes "<kind>=" and lists the open App PRs of that kind in
# OUT_DIR/open-<kind>.json, with whether their checks failed.
#
# decide runs after the candidates are built. For each kind with open App PRs,
# it merges each PR head into HEAD with git merge-tree. One open PR that gives
# the candidate tree, and whose checks did not fail, stays: the candidate of
# that kind is removed, so nothing churns. Otherwise the candidate lists every
# open App PR of that kind in CANDIDATE_ROOT/<kind>/supersedes.json. An
# unavailable upstream, or any doubt, keeps the PRs and removes the candidate.
#
# status prints one JSON object for a PR: number, url, state, head, and stop,
# the reason not to supersede it ("" when there is none).
#
# branch prints one JSON object for a PR that publish closed as superseded:
# number, branch, head, and keep, the reason not to delete its head branch
# ("" when there is none).
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/ci/upstream-refresh-supersede.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail

# The ids that internal/metadatautil/bot_merge.go pins:
# workcell-upstream-refresh[bot] and web-flow, which commits what GitHub signs.
refresh_bot_id=336560412
web_flow_id=19864447
# Attributes come from the empty tree only, as in bot merge.
empty_tree=4b825dc642cb6eb9a060e54bf8d69288fbee4904
repo="${GITHUB_REPOSITORY:?}"
jq_lib="${workcell_entry_root}/scripts/ci"
# Bot merge reads the same reviews and threads (internal/metadatautil/bot_merge.go).
reviews_query="query(\$owner: String!, \$name: String!, \$number: Int!) { repository(owner: \$owner, name: \$name) { pullRequest(number: \$number) { number latestOpinionatedReviews(first: 100) { totalCount nodes { state } } reviewThreads(first: 100) { totalCount nodes { isResolved } } } } }"

# pr_status KIND NUMBER prints the status object of one PR. The stop reasons
# are the holds of bot merge that a person causes, and any PR that the App did
# not open. Each read that fails fails the call, and the caller keeps the PR.
# Classify calls it as a condition, where errexit does not hold, so every read
# and every jq returns on failure itself; jq -e also fails on no output.
pr_status() {
  local kind="$1" number="$2" pr state head stop="" date="" data labeled
  [[ "${number}" =~ ^[1-9][0-9]{0,9}$ ]] || return 1
  pr="$(gh api "repos/${repo}/pulls/${number}")" || return 1
  state="$(jq -er 'if .merged_at then "merged" else .state end' <<<"${pr}")" || return 1
  [[ "${state}" =~ ^(open|closed|merged)$ ]] || return 1
  head="$(jq -r '.head.sha' <<<"${pr}")" || return 1
  [[ "${head}" =~ ^[0-9a-f]{40}$ ]] || return 1
  stop="$(jq -er --arg repo "${repo}" --arg kind "${kind}" --argjson bot "${refresh_bot_id}" '
    if .user.id != $bot then "the refresh App did not open it"
    elif (.head.repo.full_name // "") != $repo or .base.ref != "main" then "it is not a branch of this repository into main"
    elif (.head.ref | test("^codex/upstream-refresh-" + $kind + "-[0-9]+$") | not) then "it is not a " + $kind + " refresh branch"
    elif .draft then "a person marked it draft"
    else "" end' <<<"${pr}")" || return 1
  if [[ -z "${stop}" && "${state}" == open ]]; then
    data="$(gh api "repos/${repo}/issues/${number}/events?per_page=100")" || return 1
    labeled="$(jq 'any(.labels[]; .name == "needs-human-review")' <<<"${pr}")" || return 1
    stop="$(jq -er --argjson bot "${refresh_bot_id}" --argjson labeled "${labeled}" '
      if type != "array" then error("the events are not an array")
      elif length >= 100 then "it has too many events to read"
      elif $labeled and any(.[]; .event == "labeled" and .label.name == "needs-human-review" and .actor.id != $bot) then "a person labeled it needs-human-review"
      elif any(.[]; .event == "reopened" and .actor.id != $bot) then "a person reopened it"
      else "" end' <<<"${data}")" || return 1
  fi
  if [[ -z "${stop}" && "${state}" == open ]]; then
    data="$(gh api graphql -f owner="${repo%%/*}" -f name="${repo#*/}" -F number="${number}" -f query="${reviews_query}")" || return 1
    stop="$(jq -er --argjson number "${number}" '.data.repository.pullRequest as $p |
      if $p.number != $number then "GitHub returned the reviews of another PR"
      elif $p.latestOpinionatedReviews.totalCount != ($p.latestOpinionatedReviews.nodes | length) or any($p.latestOpinionatedReviews.nodes[]; .state == "CHANGES_REQUESTED") then "a reviewer requested changes"
      elif $p.reviewThreads.totalCount != ($p.reviewThreads.nodes | length) or any($p.reviewThreads.nodes[]; .isResolved | not) then "a review thread is open"
      else "" end' <<<"${data}")" || return 1
  fi
  if [[ -z "${stop}" && "${state}" == open ]]; then
    # A person who pushes a commit holds the PR. A merge that GitHub made, such
    # as a branch update, adds no work of a person.
    data="$(gh api "repos/${repo}/pulls/${number}/commits?per_page=100")" || return 1
    stop="$(jq -er --arg head "${head}" --argjson bot "${refresh_bot_id}" --argjson flow "${web_flow_id}" '
      if type != "array" then error("the commits are not an array")
      elif length == 0 or length >= 100 or .[-1].sha != $head then "its commit list does not end at its head"
      elif any(.[]; .commit.verification.verified != true or .commit.verification.reason != "valid") then "a commit has no valid signature"
      elif any(.[]; (.committer.id // 0) != $flow) then "a commit was not made through GitHub"
      elif any(.[]; (.parents | length) != 2 and (.author.id // 0) != $bot) then "a person pushed a commit"
      else "" end' <<<"${data}")" || return 1
    date="$(jq -r '.[-1].commit.committer.date // ""' <<<"${data}")" || return 1
  fi
  jq -c --arg state "${state}" --arg stop "${stop}" --arg date "${date}" \
    '{number, url: .html_url, state: $state, head: .head.sha, stop: $stop, head_date: $date}' <<<"${pr}"
}

# checks_failed SHA DATE prints true when a latest check run or a status of
# the head failed, or when no check ran on a head older than six hours. Bot
# merge holds such a PR, and nothing runs its checks again.
checks_failed() {
  local runs statuses
  runs="$(gh api "repos/${repo}/commits/$1/check-runs?filter=latest&per_page=100")" || return 1
  statuses="$(gh api "repos/${repo}/commits/$1/status?per_page=100")" || return 1
  jq -rn --argjson runs "${runs}" --argjson statuses "${statuses}" --arg date "$2" '
    any($runs.check_runs[]; .status == "completed" and (.conclusion | IN("failure", "timed_out", "cancelled", "startup_failure", "action_required")))
    or any($statuses.statuses[]; .state == "failure" or .state == "error")
    or ($runs.total_count == 0 and ($statuses.statuses | length) == 0 and $date != "" and (now - ($date | fromdateiso8601)) > 21600)'
}

# closed_branch KIND NUMBER prints the branch object of one PR. Only the
# branch of a closed App PR of KIND, with commits of the App alone, that still
# points at the PR head may go. Each read that fails fails the call, and the
# caller keeps the branch. Main calls it as a condition, where errexit does not
# hold, so every read and every jq returns on failure itself.
closed_branch() {
  local kind="$1" number="$2" pr head branch keep data
  [[ "${number}" =~ ^[1-9][0-9]{0,9}$ ]] || return 1
  pr="$(gh api "repos/${repo}/pulls/${number}")" || return 1
  head="$(jq -r '.head.sha' <<<"${pr}")" || return 1
  [[ "${head}" =~ ^[0-9a-f]{40}$ ]] || return 1
  branch="$(jq -r '.head.ref' <<<"${pr}")" || return 1
  keep="$(jq -er --arg repo "${repo}" --arg kind "${kind}" --argjson bot "${refresh_bot_id}" '
    if .merged_at then "it was merged"
    elif .state != "closed" then "it is not closed"
    elif .user.id != $bot then "the refresh App did not open it"
    elif (.head.repo.full_name // "") != $repo then "it is not a branch of this repository"
    elif (.head.ref | test("^codex/upstream-refresh-" + $kind + "-[0-9]+$") | not) then "it is not a " + $kind + " refresh branch"
    else "" end' <<<"${pr}")" || return 1
  if [[ -z "${keep}" ]]; then
    # A branch update of the App is a commit of the App. One that a person
    # made is not, so it keeps the branch, as does any commit of a person.
    data="$(gh api "repos/${repo}/pulls/${number}/commits?per_page=100")" || return 1
    keep="$(jq -er --arg head "${head}" --argjson bot "${refresh_bot_id}" --argjson flow "${web_flow_id}" '
      if type != "array" then error("the commits are not an array")
      elif length == 0 or length >= 100 or .[-1].sha != $head then "its commit list does not end at its head"
      elif any(.[]; (.author.id // 0) != $bot or (.committer.id // 0) != $flow) then "a commit is not one of the refresh App"
      else "" end' <<<"${data}")" || return 1
  fi
  if [[ -z "${keep}" ]]; then
    # GitHub does not move the head of a closed PR, so a push after the close
    # moves the branch away from it.
    if data="$(gh api "repos/${repo}/git/ref/heads/${branch}" 2>&1)"; then
      keep="$(jq -er --arg ref "refs/heads/${branch}" --arg head "${head}" '
        if .ref != $ref then error("GitHub returned another ref")
        elif .object.type != "commit" or .object.sha != $head then "the branch moved after the close"
        else "" end' <<<"${data}")" || return 1
    elif [[ "${data}" == *"HTTP 404"* ]]; then
      keep="the branch is already gone"
    else
      printf '%s\n' "${data}" >&2
      return 1
    fi
  fi
  jq -c --arg keep "${keep}" '{number, branch: .head.ref, head: .head.sha, keep: $keep}' <<<"${pr}"
}

classify() {
  local out="$1" list kind number numbers status blocking open entry failed url
  mkdir -p "${out}"
  : "${GITHUB_OUTPUT:?}"
  list="$(gh api "repos/${repo}/pulls?state=open&base=main&per_page=100")" || return 1
  # One page of open PRs. A full page may hide a refresh PR, so it fails.
  list="$(jq -c '
    if type != "array" then error("the open pull request list is not an array")
    elif length >= 100 then error("the open pull request list fills a page, so it may be incomplete")
    else map({number, title, url: .html_url, headRefName: .head.ref,
      isCrossRepository: ((.head.repo.full_name // "") != (.base.repo.full_name // "-"))}) end' <<<"${list}")"
  for kind in provider toolchain; do
    blocking=""
    open="[]"
    numbers="$(jq -r -L "${jq_lib}" --arg kind "${kind}" 'include "upstream-refresh-overlap"; overlaps($kind)[].number' <<<"${list}")"
    # The numbers come on fd 3, so a command in the loop cannot read them.
    while IFS= read -r number <&3; do
      [[ -n "${number}" ]] || continue
      url="$(jq -r --argjson n "${number}" 'map(select(.number == $n))[0].url' <<<"${list}")"
      [[ "${url}" =~ ^https://[^[:space:]]+/pull/[0-9]+$ ]] || return 1
      if ! status="$(pr_status "${kind}" "${number}")"; then
        echo "Cannot read the state of ${url}, so it blocks a new ${kind} candidate."
        blocking="${blocking:-${url}}"
        continue
      fi
      entry="$(jq -r '.stop' <<<"${status}")"
      if [[ -n "${entry}" ]]; then
        echo "Upstream ${kind} refresh PR ${url} stays open, and blocks a new candidate: ${entry}."
        blocking="${blocking:-${url}}"
        continue
      fi
      [[ "$(jq -r .state <<<"${status}")" == open ]] || continue
      failed="$(checks_failed "$(jq -r .head <<<"${status}")" "$(jq -r .head_date <<<"${status}")")" || failed=unknown
      open="$(jq -c --argjson status "${status}" --arg failed "${failed}" '. + [$status + {checks_failed: ($failed == "true")}]' <<<"${open}")"
      echo "Upstream ${kind} refresh PR ${url} is open; this run checks whether its candidate supersedes it."
    done 3<<<"${numbers}"
    echo "${kind}=${blocking}" >>"${GITHUB_OUTPUT}"
    printf '%s\n' "${open}" >"${out}/open-${kind}.json"
  done
}

# decide_kind KIND CANDIDATE_ROOT OUT_DIR LOG keeps the open PRs or writes the
# supersede list. It removes the candidate whenever it keeps a PR.
decide_kind() {
  local kind="$1" root="$2" out="$3" log="$4" open="$3/open-$1.json" note="$3/note-$1.md"
  local metadata="$2/$1/metadata.json" tree count entries="[]" i number head merged rc reason urls base main fetched
  [[ -s "${open}" ]] || return 0
  count="$(jq 'length' "${open}")"
  ((count > 0)) || return 0
  urls="$(jq -r 'map(.url) | join(", ")' "${open}")"
  if [[ ! -f "${metadata}" ]]; then
    echo "No new ${kind} candidate, so the open ${kind} refresh PRs stay: ${urls}" >"${note}"
    return 0
  fi
  if grep -q 'upstream-unavailable' "${log}" 2>/dev/null; then
    rm -rf "${root:?}/${kind}"
    echo "Kept the open ${kind} refresh PRs, ${urls}: an upstream was unavailable, so this run's candidate may be partial." >"${note}"
    return 0
  fi
  tree="$(jq -r .tree_oid "${metadata}")" || return 1
  base="$(jq -r .base_sha "${metadata}")" || return 1
  main="$(git rev-parse HEAD)" || return 1
  [[ "${base}" == "${main}" && "${tree}" =~ ^[0-9a-f]{40}$ ]] || return 1
  for ((i = 0; i < count; i++)); do
    number="$(jq -r ".[${i}].number" "${open}")"
    head="$(jq -r ".[${i}].head" "${open}")"
    [[ "${head}" =~ ^[0-9a-f]{40}$ ]]
    if ! git cat-file -e "${head}^{commit}" 2>/dev/null; then
      git fetch -q --no-tags origin "refs/pull/${number}/head" || return 1
      fetched="$(git rev-parse FETCH_HEAD)" || return 1
      [[ "${fetched}" == "${head}" ]] || return 1
    fi
    rc=0
    merged="$(git -c core.hooksPath=/dev/null -c attr.tree="${empty_tree}" merge-tree --write-tree --no-messages HEAD "${head}")" || rc=$?
    merged="${merged%%$'\n'*}"
    case "${rc}" in
      0) reason=differs ;;
      1) reason=conflict ;;
      *) return 1 ;;
    esac
    if [[ "${rc}" == 0 && "${merged}" == "${tree}" ]]; then
      reason=same
      [[ "$(jq -r ".[${i}].checks_failed" "${open}")" != true ]] || reason=checks
    fi
    entries="$(jq -c --argjson number "${number}" --arg head "${head}" --arg reason "${reason}" '. + [{number: $number, head: $head, reason: $reason}]' <<<"${entries}")"
  done
  if [[ "$(jq -r '.[0].reason' <<<"${entries}")" == same && "${count}" == 1 ]]; then
    rm -rf "${root:?}/${kind}"
    echo "Kept the open ${kind} refresh PR ${urls}: merged into main, it gives this run's candidate tree, and its checks did not fail." >"${note}"
    return 0
  fi
  # Of several open PRs, none stays: the new PR replaces them all.
  jq 'map(if .reason == "same" then .reason = "duplicate" else . end)' <<<"${entries}" >"${root}/${kind}/supersedes.json"
  jq -r --slurpfile open "${open}" '.[] | . as $e | "This candidate supersedes \($open[0][] | select(.number == $e.number) | .url) (\(
    {differs: "it gives another tree when merged into main", conflict: "it no longer merges cleanly into main",
     checks: "its checks failed", duplicate: "another open PR of this kind"}[.reason])). The publish job closes it after it opens the new PR."' \
    "${root}/${kind}/supersedes.json" >"${note}"
}

decide() {
  local root="$1" out="$2" kind log rc
  for kind in provider toolchain; do
    log="$3"
    [[ "${kind}" == provider ]] || log="$4"
    # errexit holds inside the subshell, because the subshell is no condition.
    set +e
    (
      set -e
      decide_kind "${kind}" "${root}" "${out}" "${log}"
    )
    rc=$?
    set -e
    if [[ "${rc}" != 0 ]]; then
      rm -rf "${root:?}/${kind}"
      echo "Kept the open ${kind} refresh PRs: the supersede check failed. See the run log." >"${out}/note-${kind}.md"
      echo "::warning::The ${kind} supersede check failed, so the open ${kind} refresh PRs stay and the ${kind} candidate is not published."
    fi
  done
}

case "${1-}:$#" in
  classify:2) classify "$2" ;;
  decide:5) decide "$2" "$3" "$4" "$5" ;;
  status:3) [[ "$2" =~ ^(provider|toolchain)$ ]] && pr_status "$2" "$3" ;;
  branch:3) [[ "$2" =~ ^(provider|toolchain)$ ]] && closed_branch "$2" "$3" ;;
  *)
    echo "Usage: $0 classify OUT_DIR | decide CANDIDATE_ROOT OUT_DIR PROVIDER_LOG TOOLCHAIN_LOG | status KIND NUMBER | branch KIND NUMBER" >&2
    exit 2
    ;;
esac

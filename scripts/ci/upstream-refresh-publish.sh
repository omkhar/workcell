#!/usr/bin/env -S BASH_ENV= ENV= bash
# Publish the upstream-refresh candidates as GitHub-signed PRs.
#
# Usage: upstream-refresh-publish.sh CANDIDATE_ROOT SCOPE_GUARD_RESULT TOOLCHAIN_GUARD_VERDICT TOOLCHAIN_REDERIVE_VERDICT AUDIT_FILE
#
# Run from a checkout of the candidate base_sha, with GH_TOKEN set to the
# upstream-refresh GitHub App token. CANDIDATE_ROOT holds a provider and a
# toolchain candidate directory, and either one can be absent. Each candidate
# is published alone from base_sha, so one cannot block or change the other.
# SCOPE_GUARD_RESULT is the guard result for the provider candidate. Only a
# provider candidate without a "passed" result gets the needs-human-review
# label, which the refresh job creates. Other PRs wait for bot merge.
# TOOLCHAIN_GUARD_VERDICT is passed:<base sha>:<tree oid> when the toolchain
# scope guard passed. TOOLCHAIN_REDERIVE_VERDICT is rederived:<base sha>:<tree
# oid> when a separate job ran the toolchain updater from the base again and
# got the same tree. The guard checks that each changed line is a pin line; the
# re-derivation checks that the pins are the ones upstream publishes. The App
# publishes the toolchain candidate only when both passed, and only when both
# name the candidate's base and tree. No PR gets auto-merge. A
# candidate that changes .github/workflows/ is not published, because the App
# has no Workflows permission. A person publishes a held candidate from a host.
# AUDIT_FILE receives the tracking-issue audit text.
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=scripts/ci/upstream-refresh-publish.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail

if [[ $# -eq 5 ]]; then
  : "${GITHUB_REPOSITORY:?}"
  : "${GITHUB_RUN_ID:?}"
  {
    echo "### Auto-publish ${GITHUB_RUN_ID}"
    echo
    echo "- run: ${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}"
  } >"$5"
  status=0
  for kind in provider toolchain; do
    [[ -e "$1/${kind}" ]] || continue
    # Start each candidate from the clean base checkout.
    git reset -q --hard HEAD
    "${workcell_entry_root}/scripts/ci/upstream-refresh-publish.sh" --candidate "$1/${kind}" "$2" "$3" "$4" "$5" "${kind}" || status=1
  done
  exit "${status}"
fi
if [[ $# -ne 7 || "$1" != --candidate ]]; then
  echo "Usage: $0 CANDIDATE_ROOT SCOPE_GUARD_RESULT TOOLCHAIN_GUARD_VERDICT TOOLCHAIN_REDERIVE_VERDICT AUDIT_FILE" >&2
  exit 2
fi
candidate_dir="$2"
scope_result="$3"
toolchain_verdict="$4"
rederive_verdict="$5"
audit_file="$6"
kind="$7"
metadata="${candidate_dir}/metadata.json"
patch="${candidate_dir}/patch"
: "${GH_TOKEN:?GH_TOKEN must hold the upstream-refresh App token}"
: "${GITHUB_REPOSITORY:?}"
: "${GITHUB_RUN_ID:?}"
host_command="./scripts/publish-upstream-refresh-pr.sh --run-id ${GITHUB_RUN_ID} --candidate ${kind}"

die() {
  echo "upstream-refresh-publish: ${kind}: $*" >&2
  exit 1
}

case "${kind}" in
  provider | toolchain) ;;
  *) die "unknown candidate kind" ;;
esac

# Each toolchain verdict names the base and the tree it checked. Without both
# verdicts the App does not publish the toolchain candidate. This hold comes
# before any GitHub call. Each verdict covers only the toolchain kind.
guard_base=""
guard_tree=""
rederive_base=""
rederive_tree=""
if [[ "${kind}" == toolchain ]]; then
  if [[ ! "${toolchain_verdict}" =~ ^passed:([0-9a-f]{40}):([0-9a-f]{40})$ ]]; then
    echo "- toolchain: not published by the App, the toolchain scope guard did not pass. Review the candidate, then publish it from a host: \`${host_command}\`" >>"${audit_file}"
    echo "::notice::The toolchain scope guard did not pass, so the App does not publish the toolchain candidate."
    exit 0
  fi
  guard_base="${BASH_REMATCH[1]}"
  guard_tree="${BASH_REMATCH[2]}"
  if [[ ! "${rederive_verdict}" =~ ^rederived:([0-9a-f]{40}):([0-9a-f]{40})$ ]]; then
    echo "- toolchain: not published by the App, the rederive job did not get the same tree from the base. Upstream may have moved since the refresh. Review the candidate, then publish it from a host: \`${host_command}\`" >>"${audit_file}"
    echo "::notice::The toolchain candidate was not re-derived, so the App does not publish it."
    exit 0
  fi
  rederive_base="${BASH_REMATCH[1]}"
  rederive_tree="${BASH_REMATCH[2]}"
  scope_result="passed on tree ${guard_tree}"
fi

meta() { jq -r "$1 // \"\"" "${metadata}"; }

[[ -f "${metadata}" && -f "${patch}" ]] || die "candidate directory is incomplete"
[[ "$(meta .repository)" == "${GITHUB_REPOSITORY}" ]] || die "candidate repository mismatch"
[[ "$(meta .workflow)" == "upstream-refresh" ]] || die "candidate workflow mismatch"
[[ "$(meta .candidate)" == "${kind}" ]] || die "candidate kind mismatch"
[[ "$(meta .run_id)" == "${GITHUB_RUN_ID}" ]] || die "candidate run id mismatch"
[[ "$(meta .base_ref)" == "refs/heads/main" ]] || die "candidate base ref must be refs/heads/main"
base_sha="$(meta .base_sha)"
tree_oid="$(meta .tree_oid)"
[[ "$(shasum -a 256 "${patch}" | awk '{print $1}')" == "$(meta .patch_sha256)" ]] || die "candidate patch digest mismatch"
[[ "$(git rev-parse HEAD)" == "${base_sha}" ]] || die "checkout is not at candidate base ${base_sha}"
if [[ "${kind}" == toolchain ]]; then
  # The tree check below then binds the published commit to the checked tree.
  [[ "${guard_base}" == "${base_sha}" ]] || die "the toolchain scope guard checked base ${guard_base}, not candidate base ${base_sha}"
  [[ "${guard_tree}" == "${tree_oid}" ]] || die "the toolchain scope guard checked tree ${guard_tree}, not candidate tree ${tree_oid}"
  [[ "${rederive_base}" == "${base_sha}" ]] || die "the rederive job used base ${rederive_base}, not candidate base ${base_sha}"
  [[ "${rederive_tree}" == "${tree_oid}" ]] || die "the rederive job got tree ${rederive_tree}, not candidate tree ${tree_oid}"
fi

if [[ "${kind}" == provider ]]; then
  title="Refresh pinned upstreams (provider)"
else
  title="Refresh pinned upstreams (toolchain)"
fi
branch="codex/upstream-refresh-${kind}-${GITHUB_RUN_ID}"
# The refresh job lists each open App PR of this kind that the candidate
# supersedes (scripts/ci/upstream-refresh-supersede.sh). Any other open PR of
# this kind stops publication. The script checks each listed PR again here.
supersedes="[]"
if [[ -e "${candidate_dir}/supersedes.json" ]]; then
  supersedes="$(jq -ce 'if type == "array" and all(.[]; (.number | type) == "number" and (.head | test("^[0-9a-f]{40}$")) and (.reason | IN("differs", "conflict", "checks", "duplicate"))) then . else error("bad supersede list") end' "${candidate_dir}/supersedes.json")" || die "the supersede list is not valid"
fi
# A legacy mixed refresh PR blocks both kinds.
open_prs="$(gh pr list --repo "${GITHUB_REPOSITORY}" --state open --base main --limit 1000 --json number,title,url,headRefName,headRefOid,isCrossRepository |
  jq -L "${workcell_entry_root}/scripts/ci" -c --arg kind "${kind}" 'include "upstream-refresh-overlap"; overlaps($kind)')"
existing_pr="$(jq -c --arg branch "${branch}" 'map(select(.headRefName == $branch))[0] // empty' <<<"${open_prs}")"
# A PR from this run means an earlier attempt stopped after it opened the PR.
# Resume its disposition. The commit checks below still run against its head.
resume=0
if [[ -n "${existing_pr}" ]]; then
  resume=1
  pr_url="$(jq -r .url <<<"${existing_pr}")"
  commit_oid="$(jq -r .headRefOid <<<"${existing_pr}")"
else
  other_pr="$(jq -c --argjson listed "${supersedes}" '[.[] | select(.number as $n | $listed | map(.number) | index($n) | not)][0] // empty' <<<"${open_prs}")"
  if [[ -n "${other_pr}" ]]; then
    echo "- ${kind}: skipped, refresh PR already open: $(jq -r .url <<<"${other_pr}")" >>"${audit_file}"
    exit 0
  fi
fi

# A newer main makes a new candidate stale. The next scheduled run rebuilds it.
# A resumed PR is already published, so staleness does not apply to it.
if [[ "${resume}" == 0 ]]; then
  remote_main="$(gh api "repos/${GITHUB_REPOSITORY}/git/ref/heads/main" --jq .object.sha)"
  if [[ "${remote_main}" != "${base_sha}" ]]; then
    echo "- ${kind}: skipped, candidate base ${base_sha} is stale against main ${remote_main}" >>"${audit_file}"
    echo "::notice::The ${kind} candidate is stale. The next run will rebuild it."
    exit 0
  fi
fi

# supersede_check NUMBER RECORDED_HEAD REASON prints the PR URL when the PR
# may still be closed, and the reason to leave it open on stderr. A failed
# read leaves it open. A branch update keeps a stale tree stale, but it runs
# the checks again, so a PR superseded for its checks must keep its head.
supersede_check() {
  local status
  status="$("${workcell_entry_root}/scripts/ci/upstream-refresh-supersede.sh" status "${kind}" "$1")" || {
    echo "its state cannot be read" >&2
    return 1
  }
  if [[ "$(jq -r .state <<<"${status}")" != open ]]; then
    echo "it is no longer open" >&2
  elif [[ -n "$(jq -r .stop <<<"${status}")" ]]; then
    jq -r .stop <<<"${status}" >&2
  elif [[ "$3" == checks && "$(jq -r .head <<<"${status}")" != "$2" ]]; then
    echo "its head changed since the refresh, so its checks run again" >&2
  else
    jq -r .url <<<"${status}"
    return 0
  fi
  return 1
}
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

# Each listed PR must still be one to supersede, or nothing is published. A PR
# that closed since the refresh needs nothing. A resumed run closes what it can.
own_number="$(jq -r '.number // ""' <<<"${existing_pr:-null}")"
rows="$(jq -r '.[] | [.number, .head, .reason] | @tsv' <<<"${supersedes}")"
targets=()
while IFS=$'\t' read -r number head reason; do
  [[ -n "${number}" && "${number}" != "${own_number}" ]] || continue
  if supersede_check "${number}" "${head}" "${reason}" >/dev/null 2>"${work}/why"; then
    targets+=("${number}"$'\t'"${head}"$'\t'"${reason}")
  elif [[ "${resume}" == 0 && "$(cat "${work}/why")" != "it is no longer open" ]]; then
    echo "- ${kind}: skipped, refresh PR #${number} is no longer one to supersede: $(cat "${work}/why")" >>"${audit_file}"
    exit 0
  fi
done <<<"${rows}"

# Apply the patch and prove it is the candidate tree.
git apply --index --binary "${patch}"
[[ "$(git write-tree)" == "${tree_oid}" ]] || die "applied tree does not match candidate tree ${tree_oid}"

# Reject symlinks, submodules, and any mode change. createCommitOnBranch
# writes regular files only. Capture each git listing and its exit status
# before the loop, so a git failure cannot look like an empty change set.
git diff --cached --raw --no-renames >"${work}/raw" || die "git diff --raw failed"
git diff --cached --name-status --no-renames -z >"${work}/name-status" || die "git diff --name-status failed"
while IFS=$' \t' read -r old_mode new_mode _ _ status_path; do
  old_mode="${old_mode#:}"
  for mode in "${old_mode}" "${new_mode}"; do
    case "${mode}" in
      000000 | 100644 | 100755) ;;
      *) die "unsupported file mode ${mode}: ${status_path}" ;;
    esac
  done
  if [[ "${old_mode}" != 000000 && "${new_mode}" != 000000 && "${old_mode}" != "${new_mode}" ]]; then
    die "mode change is not allowed: ${status_path}"
  fi
  if [[ "${old_mode}" == 000000 && "${new_mode}" == 100755 ]]; then
    die "new executable file is not allowed: ${status_path}"
  fi
done <"${work}/raw"
# The App has no Workflows permission, so a person publishes this candidate.
git diff --cached --name-only --no-renames -z >"${work}/names" || die "git diff --name-only failed"
workflow_path="$(tr '\0' '\n' <"${work}/names" | grep -m1 '^\.github/workflows/' || true)"
if [[ -n "${workflow_path}" ]]; then
  echo "- ${kind}: not published, it changes ${workflow_path}. Publish it from a host: \`${host_command}\`" >>"${audit_file}"
  echo "::notice::The ${kind} candidate changes .github/workflows/. Publish it from a host."
  exit 0
fi

# A toolchain PR lists each pin line it changes, old then new, so a reviewer
# sees every version and digest. The guard allowed only pin lines, so the
# list is the whole change.
: >"${work}/pins"
if [[ "${kind}" == toolchain ]]; then
  git diff --cached --no-renames --no-color --no-ext-diff -U0 >"${work}/pin-diff" || die "git diff of the pins failed"
  awk '/^diff --git /{header=1; next} header && /^\+\+\+ b\//{print substr($0, 7); next} /^@@/{header=0; next} !header && /^[-+]/{print}' "${work}/pin-diff" >"${work}/pins"
  [[ -s "${work}/pins" ]] || die "the toolchain candidate changes no pin line"
fi
# A provider PR lists each CLI option that its flag fixtures add or drop, with
# the class that the staged manifest gives a new one. Only option lines are read.
: >"${work}/flags"
if [[ "${kind}" == provider ]]; then
  git diff --cached --no-renames --no-color --no-ext-diff -U0 -- tests/fixtures/flags/ >"${work}/flag-diff" || die "git diff of the flag fixtures failed"
  awk '
    /^diff --git / { id = ""; next }
    /^\+\+\+ b\/tests\/fixtures\/flags\/[a-z][a-z0-9-]*\.txt$/ { id = substr($0, 28); sub(/\.txt$/, "", id); next }
    /^(\+\+\+|---) / { next }
    id != "" && length($0) <= 65 && /^[-+](-[A-Za-z0-9][A-Za-z0-9]?|--[A-Za-z0-9][A-Za-z0-9-]*)$/ && n++ < 400 { print id, substr($0, 1, 1), substr($0, 2) }
  ' "${work}/flag-diff" >"${work}/flag-changes"
  while read -r id sign flag; do
    class="gone from the help"
    if [[ "${sign}" == + ]]; then
      git show ":adapters/${id}/adapter.toml" >"${work}/manifest" || die "cannot read the staged ${id} manifest"
      class="$(awk -v flag="${flag}" '
        /^\[/ { table = $0; list = ""; next }
        table == "[flags]" && /^(allow|deny) = \[$/ { list = $1; next }
        list != "" && /^\]$/ { list = ""; next }
        list != "" { for (i = 1; i <= NF; i++) { word = $i; gsub(/[",]/, "", word); if (word == flag) { print "new, " list; exit } } }
      ' "${work}/manifest")"
    fi
    echo "- \`${flag}\` (${id}): ${class:-new, not in the manifest}" >>"${work}/flags"
  done <"${work}/flag-changes"
fi
flags_section=""
if [[ -s "${work}/flags" ]]; then
  flags_section="## CLI options

The refresh denies each new option that the manifest did not classify. A person can allow one later in its \`adapters/<id>/adapter.toml\`.

$(cat "${work}/flags")

"
fi
pins_section=""
if [[ -s "${work}/pins" ]]; then
  pins_section="## Pins

\`\`\`diff
$(cat "${work}/pins")
\`\`\`
"
fi

# Build the createCommitOnBranch file changes.
: >"${work}/additions"
: >"${work}/deletions"
while IFS= read -r -d '' status && IFS= read -r -d '' path; do
  case "${status}" in
    D) jq -n --arg path "${path}" '{path: $path}' >>"${work}/deletions" ;;
    A | M)
      # Read the staged blob, not the workspace path, so a swapped file
      # cannot reach GitHub before the tree check.
      git cat-file blob ":${path}" >"${work}/blob" || die "cannot read staged blob: ${path}"
      base64 <"${work}/blob" | tr -d '\n' >"${work}/content"
      jq -n --arg path "${path}" --rawfile contents "${work}/content" '{path: $path, contents: $contents}' >>"${work}/additions"
      ;;
    *) die "unsupported change status ${status}: ${path}" ;;
  esac
done <"${work}/name-status"

cleanup_branch() {
  [[ "${resume}" == 1 ]] || gh api -X DELETE "repos/${GITHUB_REPOSITORY}/git/refs/heads/${branch}" >/dev/null 2>&1 || true
}
fail() {
  cleanup_branch
  die "$*"
}
if [[ "${resume}" == 0 ]]; then
  if lookup="$(gh api "repos/${GITHUB_REPOSITORY}/git/ref/heads/${branch}" 2>&1)"; then
    gh api -X DELETE "repos/${GITHUB_REPOSITORY}/git/refs/heads/${branch}" >/dev/null
  elif [[ "${lookup}" != *"HTTP 404"* ]]; then
    die "cannot look up branch ${branch}: ${lookup}"
  fi
  gh api "repos/${GITHUB_REPOSITORY}/git/refs" -f "ref=refs/heads/${branch}" -f "sha=${base_sha}" >/dev/null
  headline="^F ${title} (upstream maintenance; auto-publish)"
  jq -n \
    --arg repo "${GITHUB_REPOSITORY}" --arg branch "${branch}" --arg base "${base_sha}" --arg headline "${headline}" \
    --arg body "Apply the exact upstream ${kind} refresh candidate from run ${GITHUB_RUN_ID}." \
    --slurpfile additions "${work}/additions" --slurpfile deletions "${work}/deletions" \
    '{
      query: "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }",
      variables: {input: {
        branch: {repositoryNameWithOwner: $repo, branchName: $branch},
        message: {headline: $headline, body: $body},
        expectedHeadOid: $base,
        fileChanges: {additions: $additions, deletions: $deletions}
      }}
    }' >"${work}/request.json"
  commit_oid="$(gh api graphql --input "${work}/request.json" --jq .data.createCommitOnBranch.commit.oid)" || fail "createCommitOnBranch failed"
  [[ -n "${commit_oid}" && "${commit_oid}" != null ]] || fail "createCommitOnBranch returned no commit"
fi

commit_json="$(gh api "repos/${GITHUB_REPOSITORY}/git/commits/${commit_oid}")"
[[ "$(jq -r .tree.sha <<<"${commit_json}")" == "${tree_oid}" ]] || fail "GitHub commit tree does not match candidate tree ${tree_oid}"
[[ "$(jq -r '.parents | map(.sha) | join(" ")' <<<"${commit_json}")" == "${base_sha}" ]] || fail "GitHub commit parent is not candidate base ${base_sha}"
[[ "$(jq -r .verification.verified <<<"${commit_json}")" == true ]] || fail "GitHub did not sign commit ${commit_oid}"

# The body takes no text from the artifact that the checks above did not
# cover: the diffstat comes from the applied tree and the run URL from the
# workflow context.
git diff --cached --stat --no-color >"${work}/diffstat" || die "git diff --stat failed"
run_url="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}"
rederive_line=""
if [[ "${kind}" == toolchain ]]; then
  rederive_line="- re-derived: the rederive job got tree ${rederive_tree} from base ${rederive_base}
"
fi
body_file="${work}/pr-body.md"
cat >"${body_file}" <<EOF
## Summary

- apply the exact upstream ${kind} refresh candidate from the reviewed workflow
- the commit is signed by GitHub and its tree equals the candidate tree

## Candidate

- run: ${run_url}
- base sha: \`${base_sha}\`
- patch sha256: \`$(meta .patch_sha256)\`
- tree oid: \`${tree_oid}\`
- candidate: ${kind}
- scope guard: ${scope_result}
${rederive_line}
${pins_section}${flags_section}## Diffstat

\`\`\`
$(cat "${work}/diffstat")
\`\`\`

🤖 Generated with [Claude Code](https://claude.com/claude-code)
EOF
if [[ "${resume}" == 0 ]]; then
  pr_url="$(gh pr create --repo "${GITHUB_REPOSITORY}" --base main --head "${branch}" --title "${title}" --body-file "${body_file}")" || fail "gh pr create failed"
fi

# A PR whose guard passed has no label: bot-merge.yml checks it again and
# merges it. A toolchain candidate gets here only when its guard and its
# re-derivation passed.
if [[ "${kind}" == toolchain ]]; then
  merge_line="left for bot merge (toolchain scope guard and re-derivation passed on this tree)"
elif [[ "${scope_result}" == passed ]]; then
  merge_line="left for bot merge (scope guard passed)"
else
  gh pr edit "${pr_url}" --repo "${GITHUB_REPOSITORY}" --add-label needs-human-review >/dev/null
  merge_line="labeled needs-human-review (scope guard did not pass)"
fi

cooloff_hours="$(awk -F= '/^cooloff_hours[[:space:]]*=/ {gsub(/[[:space:]]/, "", $2); print $2}' policy/provider-bumps.toml)"
{
  echo "- ${kind} PR: ${pr_url}"
  echo "- commit: \`${commit_oid}\` (GitHub-verified, tree matches candidate)"
  echo "- merge: ${merge_line}"
  if [[ "${kind}" == provider ]]; then
    echo "- cool-off: ${cooloff_hours}h policy; the candidate selects only releases older than the cutoff"
  fi
  if [[ "${kind}" == provider ]]; then
    echo "- provenance: the provider updater --apply and --check passed in the refresh job, including the verify-upstream-*-release.sh checks"
  else
    echo "- provenance: the rederive job, on its own runner with a read-only token, ran the toolchain updater from the base with the candidate's Debian snapshot and got this tree. The toolchain scope guard allowed each changed line."
  fi
  if [[ "${kind}" == provider ]]; then
    echo "- versions:"
    grep -E '^\+ARG (CLAUDE|CODEX|COPILOT|GEMINI)_[A-Z0-9_]*VERSION=' "${patch}" | sed -e 's/^+ARG /  - /' || true
    if [[ -s "${work}/flags" ]]; then
      echo "- CLI options:"
      sed -e 's/^/  /' "${work}/flags"
    fi
  else
    echo "- pins, each old line then its new line:"
    echo
    echo '```diff'
    cat "${work}/pins"
    echo '```'
  fi
  if [[ "${kind}" == provider && -s "${candidate_dir}/../provider-summary" ]]; then
    echo
    echo '```'
    cat "${candidate_dir}/../provider-summary"
    echo '```'
  fi
} >>"${audit_file}"

# delete_superseded_branch NUMBER deletes the head branch of a PR that this
# run closed as superseded, when upstream-refresh-supersede.sh branch allows
# it. It is best effort: the job log and the audit say why a branch stays, and
# no failure here fails the run. A merged PR loses its branch through GitHub.
delete_superseded_branch() {
  local status old_branch keep out nl=$'\n'
  if status="$("${workcell_entry_root}/scripts/ci/upstream-refresh-supersede.sh" branch "${kind}" "$1" 2>"${work}/branch-why")" &&
    old_branch="$(jq -er .branch <<<"${status}")" && keep="$(jq -er .keep <<<"${status}")"; then
    :
  else
    out="$(cat "${work}/branch-why")" || out=""
    echo "::warning::Kept the branch of superseded PR #$1: its state cannot be read. ${out//${nl}/ }"
    echo "- kept the branch of #$1: its state cannot be read" >>"${audit_file}"
    return 0
  fi
  if [[ -z "${keep}" && ! "${old_branch}" =~ ^codex/upstream-refresh-${kind}-[0-9]+$ ]]; then
    keep="it is not a ${kind} refresh branch"
  elif [[ -z "${keep}" && "${old_branch}" == "${branch}" ]]; then
    keep="it is the branch of this run"
  fi
  if [[ -n "${keep}" ]]; then
    echo "Kept the branch of superseded PR #$1: ${keep}."
    echo "- kept the branch of #$1: ${keep}" >>"${audit_file}"
  elif out="$(gh api -X DELETE "repos/${GITHUB_REPOSITORY}/git/refs/heads/${old_branch}" 2>&1)"; then
    echo "Deleted branch ${old_branch} of superseded PR #$1."
    echo "- deleted branch \`${old_branch}\` of #$1" >>"${audit_file}"
  else
    echo "::warning::Could not delete branch ${old_branch} of superseded PR #$1: ${out//${nl}/ }"
    echo "- could not delete branch \`${old_branch}\` of #$1; delete it by hand" >>"${audit_file}"
  fi
}

# Close each superseded PR only now that its successor is open. The check
# runs once more, so that a stop a person set in the meantime holds.
close_status=0
for target in "${targets[@]}"; do
  IFS=$'\t' read -r number head reason <<<"${target}"
  if ! old_url="$(supersede_check "${number}" "${head}" "${reason}" 2>"${work}/why")"; then
    echo "- left #${number} open: $(cat "${work}/why")" >>"${audit_file}"
    continue
  fi
  case "${reason}" in
    differs) why="merged into main, it no longer gives the tree that this run built" ;;
    conflict) why="it no longer merges cleanly into main" ;;
    checks) why="it gives the same tree, but its checks failed" ;;
    *) why="another open ${kind} refresh PR replaces it too" ;;
  esac
  body="Superseded by ${pr_url}, which run ${run_url} built from main \`${base_sha}\`: ${why}.

To keep a refresh PR open, mark it draft, request changes, or open a review thread. The refresh then leaves it alone."
  if gh api "repos/${GITHUB_REPOSITORY}/issues/${number}/comments" -f body="${body}" >/dev/null &&
    gh api -X PATCH "repos/${GITHUB_REPOSITORY}/pulls/${number}" -f state=closed >/dev/null; then
    echo "- closed ${old_url}: ${why}" >>"${audit_file}"
    delete_superseded_branch "${number}"
  else
    echo "- could not close ${old_url}; the next run supersedes it" >>"${audit_file}"
    close_status=1
  fi
done
echo "${merge_line}: ${pr_url}"
exit "${close_status}"

#!/usr/bin/env -S BASH_ENV= ENV= bash
workcell_entry_root="$(shopt -s nullglob && f="${BASH_SOURCE[0]}" r=tests/scenarios/shared/test-publish-pr-dry-run.sh && y=/usr/bin/find && { [[ -x "${y}" ]] || y=/bin/find; } && i=/usr/bin/id && { [[ -x "${i}" ]] || i=/bin/id; } && l=/bin/ls && { [[ -x "${l}" ]] || l=/usr/bin/ls; } && e=/usr/bin/getent && { [[ -x "${e}" ]] || e=/bin/getent; } && { [[ "${f}" == /* ]] || f="${PWD}/${f}"; } && cd -P -- "${f%/*}/" && d="${PWD}" && p="${d%/}/${f##*/}" && root="${p%/"${r}"}" && [[ -n "${root}" && "${root}/${r}" == "${p}" ]] && set -- "${p}" && f="${f%/*}" && while ((${#d} >= ${#root})); do cd -L -- "${f}/" && cd -P . && [[ "${PWD}" == "${d}" ]] && set -- "$@" "${d}" && d="${d%/*}" f="${f}/.." || exit 1; done && for h in scripts scripts/ci scripts/ci/lib scripts/lib scripts/lib/launcher runtime/container; do [[ ! -e "${root}/${h}" && ! -L "${root}/${h}" ]] || set -- "$@" "${root}/${h}" "${root}/${h}"/*; done && q="${root%/*}" && a=(/) && while [[ -n "${q}" ]]; do a+=("${q}") && q="${q%/*}"; done && { u="$(LC_ALL=C "${i}")" || u=""; } && g=(-perm -020) && { [[ "${u}" =~ ^uid=[0-9]+\(([^\)]+)\)\ gid=([0-9]+)\( ]] && n="${BASH_REMATCH[1]}" k="${BASH_REMATCH[2]}" && w="$(LC_ALL=C "${e}" group "${k}")" && [[ "${w}" == "${n}:"*":${k}:" ]] && j=$'\n' && o="${j}$(LC_ALL=C "${e}" passwd)" && o="${o//"${j}${n}:"/${j}#:#:#:#:}" && x=$'\n[^:\n]*:[^:\n]*:[^:\n]*:'"${k}:" && [[ ! "${o}" =~ ${x} ]] && g+=(! -gid "${k}") || :; } && { [[ "${OSTYPE}" != darwin* ]] || g+=(! -gid 80); } && bad="$("${y}" "$@" -maxdepth 0 \( ! -type d ! -type f -o ! -uid "${EUID}" ! -uid 0 -o "${g[@]}" -o -perm -002 \) -print)" && [[ -z "${bad}" ]] && bad="$("${y}" "${a[@]}" -maxdepth 0 \( ! -type d -o ! -uid "${EUID}" ! -uid 0 -o \( "${g[@]}" -o -perm -002 \) ! -perm -1000 \) -print)" && [[ -z "${bad}" ]] && if [[ "${OSTYPE}" == darwin* ]]; then z="$(LC_ALL=C "${l}" -lde -- "$@" "${a[@]}")" && x=$' allow ([^\n]*,)?(write|append|add_file|add_subdirectory|delete|delete_child|writeattr|writeextattr|writesecurity|chown)(,|\n|$)' && [[ ! "${z}" =~ ${x} ]]; else z="$(LC_ALL=C "${l}" -ld -- "$@" "${a[@]}")" && [[ $'\n'"${z}" != *$'\n'?????w????+* ]]; fi && printf '%s\n' "${root}")" || workcell_entry_root="" # fail-closed: an empty root stops the script below
[[ -n "${workcell_entry_root}" ]] || {
  echo "Run ${BASH_SOURCE[0]} from its own place in a Workcell tree that no other user can write, not through a symlink or a copy: it loads helpers from that tree. A filesystem without Unix permissions, such as WSL /mnt/c or exFAT, cannot hold such a tree." >&2
  exit 2
}
set -euo pipefail

ROOT_DIR="${workcell_entry_root}"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/workcell-publish-pr-scenario.XXXXXX")"

cleanup() {
  rm -f "${TRUSTED_GH_STUB:-}"
  rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

compute_worktree_tree_oid() {
  local repo_root="$1"
  local tmp_index=""
  local tree_oid=""

  tmp_index="$(mktemp "${TMPDIR:-/tmp}/workcell-publish-tree.XXXXXX")"
  rm -f "${tmp_index}"
  GIT_INDEX_FILE="${tmp_index}" git -C "${repo_root}" read-tree HEAD
  GIT_INDEX_FILE="${tmp_index}" git -C "${repo_root}" add -A
  tree_oid="$(GIT_INDEX_FILE="${tmp_index}" git -C "${repo_root}" write-tree)"
  rm -f "${tmp_index}"
  printf '%s\n' "${tree_oid}"
}

compute_worktree_status_sha256() {
  local repo_root="$1"

  git -C "${repo_root}" status --short --untracked-files=all | shasum -a 256 | awk '{print $1}'
}

FIXTURE="${TMP_DIR}/publish-pr-fixture"
ORIGIN="${TMP_DIR}/publish-pr-origin.git"
BRANCH_ORIGIN="${TMP_DIR}/publish-pr-branch-origin.git"
SHA256_FIXTURE="${TMP_DIR}/publish-pr-sha256-fixture"
SSH_SIGNING_KEY="${TMP_DIR}/signing_key"
ALLOWED_SIGNERS="${TMP_DIR}/allowed_signers"
WORKSPACE_SIGNING_KEY="${TMP_DIR}/workspace_signing_key"
WORKSPACE_ALLOWED_SIGNERS="${TMP_DIR}/workspace_allowed_signers"
HOST_XDG_CONFIG_HOME="${TMP_DIR}/host-xdg-config"
UNTRUSTED_GH_STUB="${TMP_DIR}/gh-stub"
GH_LOG="${TMP_DIR}/gh.log"
GH_PR_LIST_RESPONSE_FILE="${TMP_DIR}/gh-pr-list-response.json"
GH_CREATE_RACE_RESPONSE_FILE="${TMP_DIR}/gh-create-race-response.json"
GH_CREATE_RACE_MARKER="${TMP_DIR}/gh-create-race"
GH_CREATE_FAILURE_MARKER="${TMP_DIR}/gh-create-failure"
HOOK_MARKER_DIR="${TMP_DIR}/hook-markers"
TITLE_FILE="${TMP_DIR}/pr-title.txt"
BODY_FILE="${TMP_DIR}/pr-body.md"
COMMIT_MESSAGE_FILE="${TMP_DIR}/commit-message.txt"
LIVE_TITLE_FILE="${TMP_DIR}/live-pr-title.txt"
LIVE_BODY_FILE="${TMP_DIR}/live-pr-body.md"
LIVE_COMMIT_MESSAGE_FILE="${TMP_DIR}/live-commit-message.txt"
TRUSTED_BIN_DIR=""
TRUSTED_GH_STUB=""

for candidate in /opt/homebrew/bin /usr/local/bin; do
  if [[ -d "${candidate}" ]] && [[ -w "${candidate}" ]]; then
    TRUSTED_BIN_DIR="${candidate}"
    break
  fi
done
if [[ -z "${TRUSTED_BIN_DIR}" ]]; then
  echo "Skipping publish-pr scenario: missing writable trusted host bin directory"
  exit 0
fi
TRUSTED_GH_STUB="${TRUSTED_BIN_DIR}/workcell-gh-scenario-${RANDOM}-$$"

mkdir -p "${FIXTURE}" "${HOOK_MARKER_DIR}" "${HOST_XDG_CONFIG_HOME}/git"
git init -q --bare "${ORIGIN}"
git init -q --bare "${BRANCH_ORIGIN}"
git init -q "${FIXTURE}"
git -C "${FIXTURE}" config user.name "Workcell Scenario"
git -C "${FIXTURE}" config user.email "workcell-scenario@example.com"
ssh-keygen -q -t ed25519 -N '' -f "${SSH_SIGNING_KEY}" >/dev/null
ssh-keygen -q -t ed25519 -N '' -f "${WORKSPACE_SIGNING_KEY}" >/dev/null
printf 'workcell-scenario@example.com ' >"${ALLOWED_SIGNERS}"
cat "${SSH_SIGNING_KEY}.pub" >>"${ALLOWED_SIGNERS}"
printf 'workcell-scenario@example.com ' >"${WORKSPACE_ALLOWED_SIGNERS}"
cat "${WORKSPACE_SIGNING_KEY}.pub" >>"${WORKSPACE_ALLOWED_SIGNERS}"
cat >"${HOST_XDG_CONFIG_HOME}/git/config" <<EOF
[gpg]
	format = ssh
[gpg "ssh"]
	allowedSignersFile = ${ALLOWED_SIGNERS}
EOF
git -C "${FIXTURE}" config gpg.format ssh
git -C "${FIXTURE}" config user.signingkey "${SSH_SIGNING_KEY}"
git -C "${FIXTURE}" config gpg.ssh.allowedSignersFile "${ALLOWED_SIGNERS}"
git -C "${FIXTURE}" config commit.gpgsign true
git -C "${FIXTURE}" remote add origin "${ORIGIN}"

if git init -q --object-format=sha256 "${SHA256_FIXTURE}" >/dev/null 2>&1; then
  git -C "${SHA256_FIXTURE}" config user.name "Workcell Scenario"
  git -C "${SHA256_FIXTURE}" config user.email "workcell-scenario@example.com"
  git -C "${SHA256_FIXTURE}" config gpg.format ssh
  git -C "${SHA256_FIXTURE}" config user.signingkey "${SSH_SIGNING_KEY}"
  git -C "${SHA256_FIXTURE}" config commit.gpgsign true
  printf 'base\n' >"${SHA256_FIXTURE}/tracked.txt"
  git -C "${SHA256_FIXTURE}" add tracked.txt
  git -C "${SHA256_FIXTURE}" commit -q -m init
  printf 'signed sha256\n' >"${SHA256_FIXTURE}/signed.txt"
  git -C "${SHA256_FIXTURE}" add signed.txt
  git -C "${SHA256_FIXTURE}" commit -q -m "signed sha256 fixture"
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" "${ROOT_DIR}/scripts/check-publish-commit-signatures.sh" \
    --repo-root "${SHA256_FIXTURE}" \
    --base-ref HEAD~1 \
    --head-ref HEAD >/dev/null
else
  echo "Skipping publish-pr SHA-256 signature fixture: git lacks SHA-256 object-format support"
fi

printf 'base\n' >"${FIXTURE}/tracked.txt"
git -C "${FIXTURE}" add tracked.txt
git -C "${FIXTURE}" commit -q -m init
git -C "${FIXTURE}" branch -M main
git -C "${FIXTURE}" push -q -u origin main >/dev/null
git -C "${FIXTURE}" push -q "${BRANCH_ORIGIN}" main >/dev/null

git -C "${FIXTURE}" switch -q -c feature/pr-shape-safe
printf 'shape gate\n' >"${FIXTURE}/shape-check.txt"
git -C "${FIXTURE}" add shape-check.txt
git -C "${FIXTURE}" commit -q -m "shape gate fixture"
MALICIOUS_HOME="${TMP_DIR}/malicious-home"
MALICIOUS_DIFF="${TMP_DIR}/malicious-diff.sh"
MALICIOUS_MARKER="${TMP_DIR}/malicious-diff.marker"
mkdir -p "${MALICIOUS_HOME}"
cat >"${MALICIOUS_DIFF}" <<EOF
#!/bin/sh
printf 'unexpected diff.external invocation\n' >"${MALICIOUS_MARKER}"
exit 99
EOF
chmod +x "${MALICIOUS_DIFF}"
cat >"${MALICIOUS_HOME}/.gitconfig" <<EOF
[diff]
	external = ${MALICIOUS_DIFF}
EOF
shape_check_output="$(
  HOME="${MALICIOUS_HOME}" "${ROOT_DIR}/scripts/check-pr-shape.sh" \
    --repo-root "${FIXTURE}" \
    --base-ref refs/remotes/origin/main \
    --head-ref HEAD \
    --max-files 25 \
    --max-lines 1200 \
    --max-areas 8 \
    --max-binaries 0
)"
grep -q '^PR shape check passed: files=1 ' <<<"${shape_check_output}"
test ! -e "${MALICIOUS_MARKER}"
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/pr-shape-safe >/dev/null

git -C "${FIXTURE}" switch -q -c feature/existing-signed-branch
printf 'existing branch\n' >"${FIXTURE}/existing-branch.txt"
git -C "${FIXTURE}" add existing-branch.txt
git -C "${FIXTURE}" commit -q -m "existing branch fixture"
existing_branch_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/existing-signed-branch \
  --title "Existing branch title" \
  --commit-message "Unused existing branch commit" \
  --dry-run)"
grep -q '^publish_existing_commits=1$' <<<"${existing_branch_dry_run}"
grep -q '^publish_branch=feature/existing-signed-branch$' <<<"${existing_branch_dry_run}"
if grep -q -- ' add -A ' <<<"${existing_branch_dry_run}"; then
  echo "publish-pr existing branch mode should not stage the worktree" >&2
  exit 1
fi
if grep -q -- ' commit --no-verify --allow-empty -S -F ' <<<"${existing_branch_dry_run}"; then
  echo "publish-pr existing branch mode should not create another commit" >&2
  exit 1
fi
grep -q -- ' fetch --no-recurse-submodules --no-tags --prune origin +refs/heads/main:refs/remotes/origin/main' <<<"${existing_branch_dry_run}"
grep -q -- 'check-publish-commit-signatures\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD' <<<"${existing_branch_dry_run}"
grep -q -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0' <<<"${existing_branch_dry_run}"
grep -q -- ' push --no-verify --recurse-submodules=no -u origin feature/existing-signed-branch ' <<<"${existing_branch_dry_run}"
grep -q -- "gh repo view ${ORIGIN} --json nameWithOwner" <<<"${existing_branch_dry_run}"
grep -q -- "gh pr list -R ${ORIGIN} --base main --head feature/existing-signed-branch --state open --json baseRefName,headRefName,headRepository,isDraft,labels,url --limit 100" <<<"${existing_branch_dry_run}"
grep -q -- "gh pr create -R ${ORIGIN} --base main --head feature/existing-signed-branch --title Existing\\\\ branch\\\\ title --draft" <<<"${existing_branch_dry_run}"

git -C "${FIXTURE}" config --add remote.origin.pushurl 'https://user:TOKEN@github.com/fork-owner/publish-pr-fixture.git'
credential_pushurl_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/existing-signed-branch \
  --title "Credential-safe push URL" \
  --commit-message "Unused credential-safe push URL commit" \
  --dry-run)"
if grep -q 'TOKEN' <<<"${credential_pushurl_dry_run}"; then
  echo "publish-pr dry-run should not expose credentials from the origin push URL" >&2
  exit 1
fi
grep -q -- 'gh repo view https://github.com/fork-owner/publish-pr-fixture.git --json nameWithOwner' <<<"${credential_pushurl_dry_run}"
grep -q -- 'gh pr list -R https://github.com/fork-owner/publish-pr-fixture.git --base main --head feature/existing-signed-branch ' <<<"${credential_pushurl_dry_run}"
grep -q -- 'gh pr create -R https://github.com/fork-owner/publish-pr-fixture.git --base main --head feature/existing-signed-branch ' <<<"${credential_pushurl_dry_run}"

git -C "${FIXTURE}" config --add remote.origin.pushurl 'git@github.com:second-owner/publish-pr-fixture.git'
set +e
multiple_pushurl_output="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/existing-signed-branch \
  --title "Ambiguous push URLs" \
  --commit-message "Unused ambiguous push URL commit" \
  --dry-run 2>&1)"
multiple_pushurl_rc=$?
set -e
test "${multiple_pushurl_rc}" -eq 2
grep -q 'publish-pr requires exactly one origin push URL' <<<"${multiple_pushurl_output}"
if grep -q 'TOKEN' <<<"${multiple_pushurl_output}"; then
  echo "publish-pr errors should not expose credentials from ambiguous push URLs" >&2
  exit 1
fi
git -C "${FIXTURE}" config --unset-all remote.origin.pushurl

git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
set +e
existing_branch_from_main="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/existing-signed-branch \
  --title "Existing branch title" \
  --commit-message "Unused existing branch commit" \
  --dry-run 2>&1)"
existing_branch_from_main_rc=$?
set -e
test "${existing_branch_from_main_rc}" -eq 2
grep -q 'publish-pr existing-branch mode requires branch feature/existing-signed-branch to be checked out' <<<"${existing_branch_from_main}"
git -C "${FIXTURE}" branch -D feature/existing-signed-branch >/dev/null

cat >"${FIXTURE}/.git/hooks/pre-commit" <<EOF
#!/bin/sh
printf 'pre-commit\n' >"${HOOK_MARKER_DIR}/pre-commit"
exit 1
EOF
cat >"${FIXTURE}/.git/hooks/pre-push" <<EOF
#!/bin/sh
printf 'pre-push\n' >"${HOOK_MARKER_DIR}/pre-push"
exit 1
EOF
chmod +x "${FIXTURE}/.git/hooks/pre-commit" "${FIXTURE}/.git/hooks/pre-push"

printf 'worktree\n' >"${FIXTURE}/tracked.txt"
cat >"${TITLE_FILE}" <<'EOF'
Scenario PR title
EOF
cat >"${BODY_FILE}" <<'EOF'
Scenario PR body
EOF
cat >"${COMMIT_MESSAGE_FILE}" <<'EOF'
Scenario publish-pr commit

- include staged workspace changes
EOF

worktree_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-scenario \
  --title-file "${TITLE_FILE}" \
  --body-file "${BODY_FILE}" \
  --commit-message-file "${COMMIT_MESSAGE_FILE}" \
  --snapshot worktree \
  --dry-run)"

grep -q '^publish_snapshot=worktree$' <<<"${worktree_dry_run}"
grep -q '^publish_branch=feature/publish-scenario$' <<<"${worktree_dry_run}"
grep -q '^publish_base=main$' <<<"${worktree_dry_run}"
grep -q '^publish_base_mode=main$' <<<"${worktree_dry_run}"
grep -q '^publish_repo_owned_pr_checks_expected=1$' <<<"${worktree_dry_run}"
grep -q '^publish_draft=1$' <<<"${worktree_dry_run}"
grep -q -- ' -c core.fsmonitor=false -c core.multiPackIndex=false -c core.useReplaceRefs=false -c core.commitGraph=false -c core.hooksPath=/dev/null -C ' <<<"${worktree_dry_run}"
grep -q -- 'switch --quiet --no-recurse-submodules --no-guess -c feature/publish-scenario' <<<"${worktree_dry_run}"
grep -q -- ' add -A ' <<<"${worktree_dry_run}"
grep -q -- ' commit --no-verify --allow-empty -S -F ' <<<"${worktree_dry_run}"
worktree_fetch_line="$(grep -n -- ' fetch --no-recurse-submodules --no-tags --prune origin +refs/heads/main:refs/remotes/origin/main' <<<"${worktree_dry_run}" | cut -d: -f1)"
worktree_signature_line="$(grep -n -- 'check-publish-commit-signatures\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD' <<<"${worktree_dry_run}" | cut -d: -f1)"
worktree_shape_line="$(grep -n -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0' <<<"${worktree_dry_run}" | cut -d: -f1)"
test -n "${worktree_fetch_line}"
test -n "${worktree_signature_line}"
test -n "${worktree_shape_line}"
test "${worktree_fetch_line}" -lt "${worktree_signature_line}"
test "${worktree_signature_line}" -lt "${worktree_shape_line}"
# Live publish looks up the PR before it picks the shape margin and pushes.
worktree_pr_list_line="$(grep -n -- "gh pr list -R ${ORIGIN} " <<<"${worktree_dry_run}" | cut -d: -f1)"
worktree_push_line="$(grep -n -- ' push --no-verify --recurse-submodules=no -u origin feature/publish-scenario ' <<<"${worktree_dry_run}" | cut -d: -f1)"
worktree_create_line="$(grep -n -- "gh pr create -R ${ORIGIN} " <<<"${worktree_dry_run}" | cut -d: -f1)"
test "${worktree_signature_line}" -lt "$(grep -n -- "gh repo view ${ORIGIN} " <<<"${worktree_dry_run}" | cut -d: -f1)"
test "${worktree_pr_list_line}" -lt "${worktree_shape_line}"
test "${worktree_shape_line}" -lt "${worktree_push_line}"
test "${worktree_push_line}" -lt "${worktree_create_line}"
grep -q -- 'check-publish-commit-signatures\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD' <<<"${worktree_dry_run}"
grep -q -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0' <<<"${worktree_dry_run}"
grep -q -- ' push --no-verify --recurse-submodules=no -u origin feature/publish-scenario ' <<<"${worktree_dry_run}"
grep -q -- "gh pr create -R ${ORIGIN} --base main --head feature/publish-scenario --title Scenario\\\\ PR\\\\ title --draft --body-file" <<<"${worktree_dry_run}"

certified_adapter_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/certified-adapter \
  --title-file "${TITLE_FILE}" \
  --body-file "${BODY_FILE}" \
  --commit-message-file "${COMMIT_MESSAGE_FILE}" \
  --snapshot worktree \
  --approved-large-certified-adapter \
  --dry-run)"
grep -q -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0 --allow-certified-adapter-shape' <<<"${certified_adapter_dry_run}"
grep -q -- "gh pr create -R ${ORIGIN} --base main --head feature/certified-adapter --title Scenario\\\\ PR\\\\ title --label approved-large-certified-adapter --draft --body-file" <<<"${certified_adapter_dry_run}"

git -C "${FIXTURE}" add tracked.txt
index_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-index \
  --title "Index scenario title" \
  --commit-message "Index scenario commit" \
  --snapshot index \
  --dry-run)"

grep -q '^publish_snapshot=index$' <<<"${index_dry_run}"
grep -q '^publish_branch=feature/publish-index$' <<<"${index_dry_run}"
grep -q -- ' -c core.fsmonitor=false -c core.multiPackIndex=false -c core.useReplaceRefs=false -c core.commitGraph=false -c core.hooksPath=/dev/null -C ' <<<"${index_dry_run}"
grep -q -- 'switch --quiet --no-recurse-submodules --no-guess -c feature/publish-index' <<<"${index_dry_run}"
grep -q -- ' commit --no-verify --allow-empty -S -F ' <<<"${index_dry_run}"
index_fetch_line="$(grep -n -- ' fetch --no-recurse-submodules --no-tags --prune origin +refs/heads/main:refs/remotes/origin/main' <<<"${index_dry_run}" | cut -d: -f1)"
index_signature_line="$(grep -n -- 'check-publish-commit-signatures\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD' <<<"${index_dry_run}" | cut -d: -f1)"
index_shape_line="$(grep -n -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0' <<<"${index_dry_run}" | cut -d: -f1)"
test -n "${index_fetch_line}"
test -n "${index_signature_line}"
test -n "${index_shape_line}"
test "${index_fetch_line}" -lt "${index_signature_line}"
test "${index_signature_line}" -lt "${index_shape_line}"
grep -q -- 'check-publish-commit-signatures\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD' <<<"${index_dry_run}"
grep -q -- 'check-pr-shape\.sh --repo-root .* --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0' <<<"${index_dry_run}"
if grep -q -- ' add -A ' <<<"${index_dry_run}"; then
  echo "publish-pr index snapshot should not auto-stage the worktree" >&2
  exit 1
fi

set +e
missing_parity_output="$("${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-missing \
  --title "Missing parity evidence" \
  --commit-message "Missing parity evidence" \
  --dry-run 2>&1)"
missing_parity_rc=$?
set -e
test "${missing_parity_rc}" -eq 2
grep -q 'Missing local PR-parity evidence' <<<"${missing_parity_output}"

mkdir -p "$(git -C "${FIXTURE}" rev-parse --absolute-git-dir)/workcell-parity"
cat >"$(git -C "${FIXTURE}" rev-parse --absolute-git-dir)/workcell-parity/pr-parity.json" <<'EOF'
{
  "version": 1,
  "profile": "pr-parity",
  "base_branch": "main",
  "tree_oid": "deadbeef"
}
EOF
set +e
mismatched_parity_output="$("${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-mismatch \
  --title "Mismatched parity evidence" \
  --commit-message "Mismatched parity evidence" \
  --dry-run 2>&1)"
mismatched_parity_rc=$?
set -e
test "${mismatched_parity_rc}" -eq 2
grep -q 'Local PR-parity evidence does not match the tree being published' <<<"${mismatched_parity_output}"

current_tree_oid="$(compute_worktree_tree_oid "${FIXTURE}")"
current_head_oid="$(git -C "${FIXTURE}" rev-parse HEAD)"
current_base_oid="$(git -C "${FIXTURE}" rev-parse refs/remotes/origin/main)"
current_status_sha256="$(compute_worktree_status_sha256 "${FIXTURE}")"
# write_parity_evidence BRANCH records evidence for publication branch BRANCH.
write_parity_evidence() {
  cat >"$(git -C "${FIXTURE}" rev-parse --absolute-git-dir)/workcell-parity/pr-parity.json" <<EOF
{
  "version": 1,
  "profile": "pr-parity",
  "base_branch": "main",
  "publish_branch": "$1",
  "base_ref": "refs/remotes/origin/main",
  "base_oid": "${current_base_oid}",
  "head_oid": "${current_head_oid}",
  "snapshot": "worktree",
  "tree_oid": "${current_tree_oid}",
  "status_sha256": "${current_status_sha256}"
}
EOF
}
# Evidence for another publication branch was sized with that branch's PR
# shape margin, so it does not cover this one.
write_parity_evidence feature/repo-wrapper-other
set +e
branch_mismatch_output="$("${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-ok \
  --title "Repo wrapper title" \
  --commit-message "Repo wrapper commit" \
  --dry-run 2>&1)"
branch_mismatch_rc=$?
set -e
test "${branch_mismatch_rc}" -eq 2
grep -q 'Local PR-parity evidence does not match the tree being published' <<<"${branch_mismatch_output}"
grep -q -- '--publish-branch feature/repo-wrapper-ok' <<<"${branch_mismatch_output}"
write_parity_evidence feature/repo-wrapper-ok
wrapper_dry_run="$("${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-ok \
  --title "Repo wrapper title" \
  --commit-message "Repo wrapper commit" \
  --dry-run)"
grep -q '^publish_branch=feature/repo-wrapper-ok$' <<<"${wrapper_dry_run}"
grep -q '^publish_base=main$' <<<"${wrapper_dry_run}"
grep -q '^publish_snapshot=worktree$' <<<"${wrapper_dry_run}"

POISON_BIN="${TMP_DIR}/poison-bin"
POISON_MARKER="${TMP_DIR}/poisoned-tool.marker"
mkdir -p "${POISON_BIN}"
for tool in bash dirname git jq; do
  cat >"${POISON_BIN}/${tool}" <<EOF
#!/bin/sh
printf '%s\n' '${tool}' >>'${POISON_MARKER}'
exit 99
EOF
  chmod +x "${POISON_BIN}/${tool}"
done
write_parity_evidence feature/repo-wrapper-poisoned-path
poisoned_wrapper_dry_run="$(PATH="${POISON_BIN}:${PATH}" "${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-poisoned-path \
  --title "Repo wrapper poisoned PATH" \
  --commit-message "Repo wrapper poisoned PATH" \
  --dry-run)"
grep -q '^publish_branch=feature/repo-wrapper-poisoned-path$' <<<"${poisoned_wrapper_dry_run}"
test ! -e "${POISON_MARKER}"

rm -f "$(git -C "${FIXTURE}" rev-parse --absolute-git-dir)/workcell-parity/pr-parity.json"
override_dry_run="$("${ROOT_DIR}/scripts/repo-publish-pr.sh" \
  --workspace "${FIXTURE}" \
  --branch feature/repo-wrapper-override \
  --title "Repo wrapper override" \
  --commit-message "Repo wrapper override" \
  --allow-parity-override \
  --parity-override-reason "manual parity waiver for scenario" \
  --dry-run 2>&1)"
grep -q 'repo-publish-pr parity override: manual parity waiver for scenario' <<<"${override_dry_run}"
grep -q '^publish_branch=feature/repo-wrapper-override$' <<<"${override_dry_run}"

set +e
default_branch_output="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch main \
  --title "Refuse default branch" \
  --commit-message "Refuse default branch" \
  --dry-run 2>&1)"
default_branch_rc=$?
set -e
test "${default_branch_rc}" -eq 2
grep -q 'publish-pr refuses the default branch' <<<"${default_branch_output}"

set +e
unsupported_base_output="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/non-main-base \
  --base feature/review-stack \
  --title "Unsupported non-main base" \
  --commit-message "Unsupported non-main base" \
  --dry-run 2>&1)"
unsupported_base_rc=$?
set -e
test "${unsupported_base_rc}" -eq 2
grep -q 'publish-pr only supports --base main by default' <<<"${unsupported_base_output}"

allowed_non_main_dry_run="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/non-main-base \
  --base feature/review-stack \
  --allow-non-main-base \
  --title "Lower assurance non-main base" \
  --commit-message "Lower assurance non-main base" \
  --ready \
  --dry-run 2>&1)"
grep -q '^publish_base=feature/review-stack$' <<<"${allowed_non_main_dry_run}"
grep -q '^publish_base_mode=lower-assurance-non-main$' <<<"${allowed_non_main_dry_run}"
grep -q '^publish_repo_owned_pr_checks_expected=0$' <<<"${allowed_non_main_dry_run}"
grep -q '^publish_draft=1$' <<<"${allowed_non_main_dry_run}"
grep -q 'publish-pr preflight: repo-owned PR checks are not expected for --base feature/review-stack' <<<"${allowed_non_main_dry_run}"
grep -q 'normal main-based PR validation and merge gating do not apply to that PR shape' <<<"${allowed_non_main_dry_run}"
grep -q -- "gh pr create -R ${ORIGIN} --base feature/review-stack --head feature/non-main-base --title Lower\\\\ assurance\\\\ non-main\\\\ base --draft --body ''" <<<"${allowed_non_main_dry_run}"

no_remote_fixture="${TMP_DIR}/publish-pr-no-remote"
git init -q "${no_remote_fixture}"
set +e
missing_remote_output="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${no_remote_fixture}" \
  --branch feature/missing-origin \
  --title "Missing origin" \
  --commit-message "Missing origin" \
  --dry-run 2>&1)"
missing_remote_rc=$?
set -e
test "${missing_remote_rc}" -eq 2
grep -q 'publish-pr requires exactly one origin push URL' <<<"${missing_remote_output}"

git -C "${FIXTURE}" reset tracked.txt >/dev/null
printf 'live publish\n' >"${FIXTURE}/tracked.txt"
cat >"${LIVE_TITLE_FILE}" <<'EOF'
Live scenario title
EOF
cat >"${LIVE_BODY_FILE}" <<'EOF'
Live scenario body
EOF
cat >"${LIVE_COMMIT_MESSAGE_FILE}" <<'EOF'
Live scenario commit
EOF
cat >"${UNTRUSTED_GH_STUB}" <<EOF
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "\$*" >"${GH_LOG}"
printf 'https://example.invalid/pr/123\n'
EOF
chmod +x "${UNTRUSTED_GH_STUB}"

set +e
untrusted_gh_output="$("${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-live \
  --gh-bin "${UNTRUSTED_GH_STUB}" \
  --title-file "${LIVE_TITLE_FILE}" \
  --body-file "${LIVE_BODY_FILE}" \
  --commit-message-file "${LIVE_COMMIT_MESSAGE_FILE}" \
  --dry-run 2>&1)"
untrusted_gh_rc=$?
set -e
test "${untrusted_gh_rc}" -eq 2
grep -q 'gh-bin must point to a trusted host executable path' <<<"${untrusted_gh_output}"

set +e
host_gh_output="$(HOST_GH_BIN="${UNTRUSTED_GH_STUB}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-live \
  --title-file "${LIVE_TITLE_FILE}" \
  --body-file "${LIVE_BODY_FILE}" \
  --commit-message-file "${LIVE_COMMIT_MESSAGE_FILE}" \
  --dry-run 2>&1)"
host_gh_rc=$?
set -e
test "${host_gh_rc}" -eq 2
grep -q 'HOST_GH_BIN must point to a trusted host executable path' <<<"${host_gh_output}"

cat >"${TRUSTED_GH_STUB}" <<EOF
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "\$*" >>"${GH_LOG}"
if [[ "\${1:-} \${2:-}" == "repo view" ]]; then
  printf '{"nameWithOwner":"example/publish-pr-fixture"}\n'
  exit 0
fi
if [[ "\${1:-} \${2:-}" == "pr list" ]]; then
  if [[ -f "${GH_PR_LIST_RESPONSE_FILE}" ]]; then
    cat "${GH_PR_LIST_RESPONSE_FILE}"
  else
    printf '[]\n'
  fi
  exit 0
fi
if [[ "\${1:-} \${2:-}" == "pr create" ]]; then
  if [[ -f "${GH_CREATE_RACE_MARKER}" ]]; then
    cp "${GH_CREATE_RACE_RESPONSE_FILE}" "${GH_PR_LIST_RESPONSE_FILE}"
    rm -f "${GH_CREATE_RACE_MARKER}"
    exit 1
  fi
  if [[ -f "${GH_CREATE_FAILURE_MARKER}" ]]; then
    exit 1
  fi
  printf 'https://example.invalid/pr/123\n'
  exit 0
fi
exit 2
EOF
chmod +x "${TRUSTED_GH_STUB}"

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" switch -q -c feature/workspace-local-signer
git -C "${FIXTURE}" config user.signingkey "${WORKSPACE_SIGNING_KEY}"
git -C "${FIXTURE}" config gpg.ssh.allowedSignersFile "${WORKSPACE_ALLOWED_SIGNERS}"
printf 'workspace local signer\n' >"${FIXTURE}/workspace-local-signer.txt"
git -C "${FIXTURE}" add workspace-local-signer.txt
git -C "${FIXTURE}" commit -q --no-verify -m "workspace local signer fixture"
git -C "${FIXTURE}" verify-commit HEAD >/dev/null 2>&1
rm -f "${GH_LOG}"
set +e
workspace_local_signer_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/workspace-local-signer \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Workspace local signer branch" \
  --commit-message "Unused workspace local signer branch commit" \
  2>&1)"
workspace_local_signer_rc=$?
set -e
test "${workspace_local_signer_rc}" -eq 2
grep -q 'publish-pr requires verifiable signed commits' <<<"${workspace_local_signer_output}"
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/workspace-local-signer; then
  echo "publish-pr should not trust a workspace-local signer config" >&2
  exit 1
fi
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/workspace-local-signer >/dev/null
git -C "${FIXTURE}" config user.signingkey "${SSH_SIGNING_KEY}"
git -C "${FIXTURE}" config gpg.ssh.allowedSignersFile "${ALLOWED_SIGNERS}"

git -C "${FIXTURE}" switch -q -c feature/poisoned-fetch
printf 'poisoned fetch unsigned ancestor\n' >"${FIXTURE}/poisoned-fetch-unsigned.txt"
git -C "${FIXTURE}" add poisoned-fetch-unsigned.txt
git -C "${FIXTURE}" -c commit.gpgsign=false commit -q --no-verify --no-gpg-sign -m "poisoned fetch unsigned ancestor"
printf 'poisoned fetch signed descendant\n' >"${FIXTURE}/poisoned-fetch-signed.txt"
git -C "${FIXTURE}" add poisoned-fetch-signed.txt
git -C "${FIXTURE}" commit -q --no-verify -m "poisoned fetch signed descendant"
git -C "${FIXTURE}" config remote.origin.fetch '+refs/heads/main:refs/remotes/origin/not-main'
git -C "${FIXTURE}" update-ref refs/remotes/origin/main HEAD~1
rm -f "${GH_LOG}"
set +e
poisoned_fetch_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/poisoned-fetch \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Poisoned fetch branch" \
  --commit-message "Unused poisoned fetch branch commit" \
  2>&1)"
poisoned_fetch_rc=$?
set -e
test "${poisoned_fetch_rc}" -eq 2
grep -q 'publish-pr requires verifiable signed commits' <<<"${poisoned_fetch_output}"
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/poisoned-fetch; then
  echo "publish-pr should not trust a poisoned remote fetch refspec" >&2
  exit 1
fi
git -C "${FIXTURE}" config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/poisoned-fetch >/dev/null

git -C "${FIXTURE}" switch -q -c feature/replace-ref
printf 'replace ref unsigned ancestor\n' >"${FIXTURE}/replace-ref-unsigned.txt"
git -C "${FIXTURE}" add replace-ref-unsigned.txt
git -C "${FIXTURE}" -c commit.gpgsign=false commit -q --no-verify --no-gpg-sign -m "replace ref unsigned ancestor"
printf 'replace ref signed descendant\n' >"${FIXTURE}/replace-ref-signed.txt"
git -C "${FIXTURE}" add replace-ref-signed.txt
git -C "${FIXTURE}" commit -q --no-verify -m "replace ref signed descendant"
replace_tree="$(git -C "${FIXTURE}" show -s --format=%T HEAD)"
replacement_commit="$(git -C "${FIXTURE}" commit-tree -S "${replace_tree}" -p origin/main -m "replacement signed descendant")"
git -C "${FIXTURE}" replace HEAD "${replacement_commit}"
rm -f "${GH_LOG}"
set +e
replace_ref_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/replace-ref \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Replace ref branch" \
  --commit-message "Unused replace ref branch commit" \
  2>&1)"
replace_ref_rc=$?
set -e
test "${replace_ref_rc}" -eq 2
grep -q 'publish-pr requires verifiable signed commits' <<<"${replace_ref_output}"
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/replace-ref; then
  echo "publish-pr should ignore local replace refs during signature checks" >&2
  exit 1
fi
git -C "${FIXTURE}" replace -d "$(git -C "${FIXTURE}" rev-parse HEAD)" >/dev/null
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/replace-ref >/dev/null

git -C "${FIXTURE}" switch -q -c feature/graft-ref
printf 'graft ref unsigned ancestor\n' >"${FIXTURE}/graft-ref-unsigned.txt"
git -C "${FIXTURE}" add graft-ref-unsigned.txt
git -C "${FIXTURE}" -c commit.gpgsign=false commit -q --no-verify --no-gpg-sign -m "graft ref unsigned ancestor"
printf 'graft ref signed descendant\n' >"${FIXTURE}/graft-ref-signed.txt"
git -C "${FIXTURE}" add graft-ref-signed.txt
git -C "${FIXTURE}" commit -q --no-verify -m "graft ref signed descendant"
graft_head="$(git -C "${FIXTURE}" rev-parse HEAD)"
graft_parent="$(git -C "${FIXTURE}" rev-parse origin/main)"
graft_file="$(git -C "${FIXTURE}" rev-parse --absolute-git-dir)/info/grafts"
printf '%s %s\n' "${graft_head}" "${graft_parent}" >"${graft_file}"
rm -f "${GH_LOG}"
set +e
graft_ref_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/graft-ref \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Graft ref branch" \
  --commit-message "Unused graft ref branch commit" \
  2>&1)"
graft_ref_rc=$?
set -e
test "${graft_ref_rc}" -eq 2
grep -q 'Remove info/grafts from the Git directory' <<<"${graft_ref_output}"
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/graft-ref; then
  echo "publish-pr should refuse a workspace with info/grafts" >&2
  exit 1
fi
rm -f "${graft_file}"
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/graft-ref >/dev/null

git -C "${FIXTURE}" switch -q -c feature/unsigned-existing
printf 'unsigned existing\n' >"${FIXTURE}/unsigned-existing.txt"
git -C "${FIXTURE}" add unsigned-existing.txt
git -C "${FIXTURE}" -c commit.gpgsign=false commit -q --no-verify --no-gpg-sign -m "unsigned existing fixture"
rm -f "${GH_LOG}"
set +e
unsigned_existing_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/unsigned-existing \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Unsigned existing branch" \
  --commit-message "Unused unsigned existing branch commit" \
  2>&1)"
unsigned_existing_rc=$?
set -e
test "${unsigned_existing_rc}" -eq 2
grep -q 'publish-pr requires verifiable signed commits' <<<"${unsigned_existing_output}"
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/unsigned-existing; then
  echo "publish-pr should not push an unsigned existing branch" >&2
  exit 1
fi
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/unsigned-existing >/dev/null

git -C "${FIXTURE}" switch -q -c feature/unsigned-ancestor
printf 'unsigned ancestor\n' >"${FIXTURE}/unsigned-ancestor.txt"
git -C "${FIXTURE}" add unsigned-ancestor.txt
git -C "${FIXTURE}" -c commit.gpgsign=false commit -q --no-verify --no-gpg-sign -m "unsigned ancestor fixture"
printf 'signed descendant\n' >"${FIXTURE}/signed-descendant.txt"
rm -f "${GH_LOG}"
set +e
unsigned_ancestor_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/unsigned-ancestor \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Unsigned ancestor branch" \
  --commit-message "Signed descendant fixture" \
  2>&1)"
unsigned_ancestor_rc=$?
set -e
test "${unsigned_ancestor_rc}" -eq 2
grep -q 'publish-pr requires verifiable signed commits' <<<"${unsigned_ancestor_output}"
git -C "${FIXTURE}" verify-commit HEAD >/dev/null 2>&1
test ! -e "${GH_LOG}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/unsigned-ancestor; then
  echo "publish-pr should not push a branch with an unsigned ancestor" >&2
  exit 1
fi
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main
git -C "${FIXTURE}" branch -D feature/unsigned-ancestor >/dev/null

git config --file "${HOST_XDG_CONFIG_HOME}/git/config" \
  'includeIf.onbranch:feature/branch-conditioned-destination.path' \
  "${TMP_DIR}/branch-conditioned-origin.gitconfig"
git config --file "${TMP_DIR}/branch-conditioned-origin.gitconfig" \
  remote.origin.pushurl \
  "${BRANCH_ORIGIN}"
printf 'branch-conditioned destination\n' >"${FIXTURE}/tracked.txt"
set +e
branch_destination_dry_run="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/branch-conditioned-destination \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Branch-conditioned destination" \
    --commit-message "Branch-conditioned destination fixture" \
    --dry-run 2>&1
)"
branch_destination_dry_run_rc=$?
set -e
test "${branch_destination_dry_run_rc}" -eq 2
grep -q 'dry-run cannot safely resolve branch-conditioned Git configuration' <<<"${branch_destination_dry_run}"
rm -f "${GH_LOG}"
branch_destination_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/branch-conditioned-destination \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Branch-conditioned destination" \
    --commit-message "Branch-conditioned destination fixture" \
    2>"${TMP_DIR}/publish-branch-conditioned-destination.stderr"
)"
grep -q '^publish_pr_url=https://example.invalid/pr/123$' <<<"${branch_destination_output}"
grep -q "^repo view ${BRANCH_ORIGIN} --json nameWithOwner$" "${GH_LOG}"
grep -q "^pr list -R ${BRANCH_ORIGIN} --base main --head feature/branch-conditioned-destination " "${GH_LOG}"
grep -q "^pr create -R ${BRANCH_ORIGIN} --base main --head feature/branch-conditioned-destination " "${GH_LOG}"
git --git-dir="${BRANCH_ORIGIN}" show-ref --verify --quiet refs/heads/feature/branch-conditioned-destination
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/branch-conditioned-destination; then
  echo "publish-pr should not push the branch-conditioned destination to the pre-switch origin" >&2
  exit 1
fi
branch_destination_checked_out_dry_run="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/branch-conditioned-destination \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Branch-conditioned destination" \
    --commit-message "Unused branch-conditioned destination fixture" \
    --dry-run
)"
grep -q -- "repo view ${BRANCH_ORIGIN} --json nameWithOwner" <<<"${branch_destination_checked_out_dry_run}"
git config --file "${HOST_XDG_CONFIG_HOME}/git/config" \
  --unset-all \
  'includeIf.onbranch:feature/branch-conditioned-destination.path'
git -C "${FIXTURE}" switch -q main
git -C "${FIXTURE}" reset -q --hard origin/main

printf 'live publish\n' >"${FIXTURE}/tracked.txt"
rm -f "${GH_LOG}"
publish_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title-file "${LIVE_TITLE_FILE}" \
    --body-file "${LIVE_BODY_FILE}" \
    --commit-message-file "${LIVE_COMMIT_MESSAGE_FILE}" \
    2>"${TMP_DIR}/publish-live.stderr"
)"
grep -q '^publish_branch=feature/publish-live$' <<<"${publish_output}"
grep -q '^publish_base=main$' <<<"${publish_output}"
grep -q '^publish_pr_url=https://example.invalid/pr/123$' <<<"${publish_output}"
grep -q '^publish_snapshot=worktree$' <<<"${publish_output}"
grep -q '^PR shape budget remaining: .* margin=0\.66$' <<<"${publish_output}"
grep -q "^repo view ${ORIGIN} --json nameWithOwner$" "${GH_LOG}"
grep -q "^pr list -R ${ORIGIN} --base main --head feature/publish-live --state open --json baseRefName,headRefName,headRepository,isDraft,labels,url --limit 100$" "${GH_LOG}"
grep -q "^pr create -R ${ORIGIN} --base main --head feature/publish-live --title Live scenario title --draft --body-file " "${GH_LOG}"

publish_head="$(git -C "${FIXTURE}" rev-parse HEAD)"
remote_head="$(git --git-dir="${ORIGIN}" rev-parse refs/heads/feature/publish-live)"
test "${publish_head}" = "${remote_head}"
git -C "${FIXTURE}" verify-commit "${publish_head}" >/dev/null 2>&1
test ! -e "${HOOK_MARKER_DIR}/pre-commit"
test ! -e "${HOOK_MARKER_DIR}/pre-push"

cat >"${GH_PR_LIST_RESPONSE_FILE}" <<'EOF'
[
  {"baseRefName":"main","headRefName":"feature/publish-live","headRepository":{"nameWithOwner":"attacker/fork"}},
  {"baseRefName":"main","headRefName":"feature/publish-live","headRepository":null}
]
EOF
rm -f "${GH_LOG}"
foreign_fork_publish_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Origin PR after foreign collision" \
    --commit-message "Unused foreign collision commit" \
    2>"${TMP_DIR}/publish-foreign-collision.stderr"
)"
grep -q '^publish_pr_url=https://example.invalid/pr/123$' <<<"${foreign_fork_publish_output}"
grep -q "^pr create -R ${ORIGIN} --base main --head feature/publish-live " "${GH_LOG}"

cat >"${GH_PR_LIST_RESPONSE_FILE}" <<'EOF'
[{"baseRefName":"main","headRefName":"feature/publish-live","headRepository":{"nameWithOwner":"example/publish-pr-fixture"},"isDraft":false,"labels":[],"url":"https://example.invalid/pr/existing"}]
EOF
rm -f "${GH_LOG}"
existing_publish_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Ignored existing PR title" \
    --body "Ignored existing PR body" \
    --commit-message "Unused existing PR commit" \
    2>"${TMP_DIR}/publish-existing.stderr"
)"
grep -q '^publish_branch=feature/publish-live$' <<<"${existing_publish_output}"
grep -q '^publish_pr_url=https://example.invalid/pr/existing$' <<<"${existing_publish_output}"
grep -q '^PR shape budget remaining: .* margin=1\.0$' <<<"${existing_publish_output}"
grep -q "^pr list -R ${ORIGIN} --base main --head feature/publish-live --state open --json baseRefName,headRefName,headRepository,isDraft,labels,url --limit 100$" "${GH_LOG}"
if grep -q '^pr create ' "${GH_LOG}"; then
  echo "publish-pr should reuse the matching open pull request instead of creating another" >&2
  exit 1
fi
rm -f "${GH_PR_LIST_RESPONSE_FILE}"

cat >"${GH_CREATE_RACE_RESPONSE_FILE}" <<'EOF'
[{"baseRefName":"main","headRefName":"feature/publish-live","headRepository":{"nameWithOwner":"example/publish-pr-fixture"},"isDraft":true,"labels":[],"url":"https://example.invalid/pr/race-winner"}]
EOF
touch "${GH_CREATE_RACE_MARKER}"
rm -f "${GH_LOG}"
race_publish_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Race-safe publication" \
    --commit-message "Unused race-safe publication commit" \
    2>"${TMP_DIR}/publish-race.stderr"
)"
grep -q '^publish_pr_url=https://example.invalid/pr/race-winner$' <<<"${race_publish_output}"
test "$(grep -c "^pr list -R ${ORIGIN} " "${GH_LOG}")" -eq 2
test "$(grep -c "^pr create -R ${ORIGIN} " "${GH_LOG}")" -eq 1
rm -f "${GH_PR_LIST_RESPONSE_FILE}"

touch "${GH_CREATE_FAILURE_MARKER}"
rm -f "${GH_LOG}"
set +e
create_failure_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Failed publication" \
    --commit-message "Unused failed publication commit" \
    2>&1
)"
create_failure_rc=$?
set -e
test "${create_failure_rc}" -eq 1
if grep -q '^publish_pr_url=' <<<"${create_failure_output}"; then
  echo "publish-pr should not emit a PR URL when create and race lookup both fail" >&2
  exit 1
fi
test "$(grep -c "^pr list -R ${ORIGIN} " "${GH_LOG}")" -eq 2
test "$(grep -c "^pr create -R ${ORIGIN} " "${GH_LOG}")" -eq 1
rm -f "${GH_CREATE_FAILURE_MARKER}"

printf '[{}]\n' >"${GH_CREATE_RACE_RESPONSE_FILE}"
touch "${GH_CREATE_RACE_MARKER}"
rm -f "${GH_LOG}"
set +e
race_lookup_failure_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-live \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Invalid race lookup" \
    --commit-message "Unused invalid race lookup commit" \
    2>&1
)"
race_lookup_failure_rc=$?
set -e
test "${race_lookup_failure_rc}" -eq 1
grep -q 'existing pull request lookup returned an incomplete entry at index 0' <<<"${race_lookup_failure_output}"
test "$(grep -c "^pr list -R ${ORIGIN} " "${GH_LOG}")" -eq 2
test "$(grep -c "^pr create -R ${ORIGIN} " "${GH_LOG}")" -eq 1
rm -f "${GH_PR_LIST_RESPONSE_FILE}"

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
for index in $(seq 1 26); do
  printf 'broad %02d\n' "${index}" >"${FIXTURE}/broad-${index}.txt"
done

set +e
broad_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-too-broad \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Broad scenario title" \
  --body "Broad scenario body" \
  --commit-message "Broad scenario commit" \
  2>&1)"
broad_rc=$?
set -e
test "${broad_rc}" -eq 2
grep -q 'PR shape check failed' <<<"${broad_output}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/publish-too-broad; then
  echo "publish-pr should not push an over-broad branch" >&2
  exit 1
fi

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
for index in $(seq 1 26); do
  printf 'certified adapter broad %02d\n' "${index}" >"${FIXTURE}/certified-adapter-${index}.txt"
done
certified_publish_output="$(
  XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
    --workspace "${FIXTURE}" \
    --branch feature/publish-certified-adapter \
    --gh-bin "${TRUSTED_GH_STUB}" \
    --title "Certified adapter scenario title" \
    --body "Certified adapter scenario body" \
    --commit-message "Certified adapter scenario commit" \
    --approved-large-certified-adapter \
    2>"${TMP_DIR}/publish-certified-adapter.stderr"
)"
grep -q 'PR shape check passed with approved certified-adapter override' <<<"${certified_publish_output}"
grep -q '^PR shape budget remaining: files=[0-9]* lines=[0-9]* areas=[0-9]* binary_files=0 margin=' <<<"${certified_publish_output}"
grep -q '^publish_branch=feature/publish-certified-adapter$' <<<"${certified_publish_output}"
grep -q '^publish_pr_url=https://example.invalid/pr/123$' <<<"${certified_publish_output}"
grep -q "^pr create -R ${ORIGIN} --base main --head feature/publish-certified-adapter --title Certified adapter scenario title --label approved-large-certified-adapter --draft --body Certified adapter scenario body$" "${GH_LOG}"
if ! git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/publish-certified-adapter; then
  echo "publish-pr should push a bounded certified-adapter branch when explicitly approved" >&2
  exit 1
fi

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
printf '\x00\x01binary\n' >"${FIXTURE}/artifact.bin"
git -C "${FIXTURE}" add .
git -C "${FIXTURE}" commit -q --no-verify -m "certified small binary shape fixture"

set +e
certified_small_binary_shape_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" \
  --base-ref refs/remotes/origin/main \
  --head-ref HEAD \
  --max-files 25 \
  --max-lines 1200 \
  --max-areas 8 \
  --max-binaries 1 \
  --allow-certified-adapter-shape \
  2>&1)"
certified_small_binary_shape_rc=$?
set -e
test "${certified_small_binary_shape_rc}" -eq 2
grep -q 'certified_adapter_binary_files=1 (limit=0)' <<<"${certified_small_binary_shape_output}"

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
for index in $(seq 1 26); do
  printf 'certified adapter binary broad %02d\n' "${index}" >"${FIXTURE}/certified-adapter-binary-${index}.txt"
done
printf '\x00\x01binary\n' >"${FIXTURE}/artifact.bin"
git -C "${FIXTURE}" add .
git -C "${FIXTURE}" commit -q --no-verify -m "certified binary shape fixture"

set +e
certified_binary_shape_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" \
  --base-ref refs/remotes/origin/main \
  --head-ref HEAD \
  --max-files 25 \
  --max-lines 1200 \
  --max-areas 8 \
  --max-binaries 1 \
  --allow-certified-adapter-shape \
  2>&1)"
certified_binary_shape_rc=$?
set -e
test "${certified_binary_shape_rc}" -eq 2
grep -q 'certified_adapter_binary_files=1 (limit=0)' <<<"${certified_binary_shape_output}"

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
for index in $(seq 1 8); do
  printf 'margin fixture %02d\n' "${index}" >"${FIXTURE}/margin-${index}.txt"
done
git -C "${FIXTURE}" add .
git -C "${FIXTURE}" commit -q --no-verify -m "margin shape fixture"

# Negative control: 8 files fit a 10-file limit at full margin and overflow it at 0.5.
margin_full_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" --base-ref refs/remotes/origin/main --head-ref HEAD \
  --max-files 10 --max-lines 1200 --max-areas 8 --max-binaries 0 --margin 1.0 2>&1)"
grep -q '^PR shape budget remaining: files=2 lines=1192 areas=7 binary_files=0 margin=1\.0$' <<<"${margin_full_output}"
set +e
margin_half_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" --base-ref refs/remotes/origin/main --head-ref HEAD \
  --max-files 10 --max-lines 1200 --max-areas 8 --max-binaries 0 --margin 0.5 2>&1)"
margin_half_rc=$?
margin_bad_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" --base-ref refs/remotes/origin/main --head-ref HEAD \
  --margin 1.5 2>&1)"
margin_bad_rc=$?
set -e
test "${margin_half_rc}" -eq 2
grep -q 'changed_files=8 (limit=5)' <<<"${margin_half_output}"
test "${margin_bad_rc}" -eq 2
grep -q -- '--margin must be 0.01 to 1.0' <<<"${margin_bad_output}"
# pre-merge asks publish-pr's Go owner for the margin: only an open PR from
# this repository lifts it, and a lookup that is not an array of complete
# entries stops pre-merge instead of falling back to 0.66.
MARGIN_BIN_DIR="$(mktemp -d "${TMPDIR:-/tmp}/publish-pr-margin-bin.XXXXXX")"
(cd "${ROOT_DIR}" && go build -o "${MARGIN_BIN_DIR}/workcell-citools" ./cmd/workcell-citools)
# ROOT_DIR is the fixture here, so the go run seam runs the prebuilt binary.
# $2 is the publication branch (default main, the checked-out branch).
resolve_margin() {
  printf '%s\n' "$1" >"${GH_PR_LIST_RESPONSE_FILE}"
  PATH="${MARGIN_BIN_DIR}:${PATH}" HOST_GH_BIN="${TRUSTED_GH_STUB}" GH_REPO=wrong/repo bash -c '
    set -euo pipefail
    ROOT_DIR="$1"; BASE_BRANCH=main; SHAPE_MARGIN=auto; PUBLISH_BRANCH="$3"
    eval "$(sed -n "/^resolve_shape_margin()/,/^}/p" "$2")"
    run_go_in_repo() { shift 3; workcell-citools "$@"; }
    resolve_shape_margin' _ "${FIXTURE}" "${ROOT_DIR}/scripts/pre-merge.sh" "${2-main}"
}
margin_pr() {
  printf '[{"baseRefName":"main","headRefName":"main","headRepository":{"nameWithOwner":"%s"},"isDraft":false,"labels":[],"url":"https://example.invalid/pr/1"}]' "$1"
}
: >"${GH_LOG}"
test "$(resolve_margin "$(margin_pr fork/publish-pr-fixture)")" = "0.66"
test "$(resolve_margin "$(margin_pr example/publish-pr-fixture)")" = "1.0"
test "$(resolve_margin '[]')" = "0.66"
grep -q "^pr list -R ${ORIGIN} --base main --head main --state open " "${GH_LOG}"
# The lookup follows the publication branch, not the checked-out main: the
# open PR for main does not lift the margin for feature/next.
: >"${GH_LOG}"
test "$(resolve_margin "$(margin_pr example/publish-pr-fixture)" feature/next)" = "0.66"
grep -q "^pr list -R ${ORIGIN} --base main --head feature/next --state open " "${GH_LOG}"
for bad_list in 'not json' '{}' '[{}]' '[{"baseRefName":"main","headRefName":"main","headRepository":{},"isDraft":false,"labels":[],"url":"u"}]'; do
  set +e
  margin_fail_output="$(resolve_margin "${bad_list}" 2>&1)"
  margin_fail_rc=$?
  set -e
  test "${margin_fail_rc}" -ne 0
  grep -q 'cannot look up the open PR for the shape margin; retry or pass --shape-margin' <<<"${margin_fail_output}"
done
# A detached HEAD gives pre-merge no branch, and it may still head an open
# PR, so the lookup fails closed.
set +e
margin_detached_output="$(resolve_margin '[]' '' 2>&1)"
margin_detached_rc=$?
set -e
test "${margin_detached_rc}" -ne 0
grep -q 'publish-pr shape margin requires a publication branch' <<<"${margin_detached_output}"
grep -q 'cannot look up the open PR for the shape margin; retry or pass --shape-margin' <<<"${margin_detached_output}"
rm -f "${GH_PR_LIST_RESPONSE_FILE}"
rm -rf "${MARGIN_BIN_DIR}"

# An explicit limit of 0 is not raised to 1 by the margin floor.
set +e
margin_zero_output="$("${ROOT_DIR}/scripts/check-pr-shape.sh" \
  --repo-root "${FIXTURE}" --base-ref refs/remotes/origin/main --head-ref HEAD \
  --max-files 0 --max-lines 1200 --max-areas 8 --max-binaries 0 --margin 1.0 2>&1)"
margin_zero_rc=$?
set -e
test "${margin_zero_rc}" -eq 2
grep -q 'changed_files=8 (limit=0)' <<<"${margin_zero_output}"

git -C "${FIXTURE}" switch -C main >/dev/null
git -C "${FIXTURE}" reset -q --hard origin/main
printf '\x00\x01binary\n' >"${FIXTURE}/artifact.bin"

set +e
binary_output="$(XDG_CONFIG_HOME="${HOST_XDG_CONFIG_HOME}" bash "${ROOT_DIR}/scripts/workcell" publish-pr \
  --workspace "${FIXTURE}" \
  --branch feature/publish-binary \
  --gh-bin "${TRUSTED_GH_STUB}" \
  --title "Binary scenario title" \
  --body "Binary scenario body" \
  --commit-message "Binary scenario commit" \
  2>&1)"
binary_rc=$?
set -e
test "${binary_rc}" -eq 2
grep -q 'PR shape check failed' <<<"${binary_output}"
grep -q 'binary_files=1 (limit=0)' <<<"${binary_output}"
if git --git-dir="${ORIGIN}" show-ref --verify --quiet refs/heads/feature/publish-binary; then
  echo "publish-pr should not push a binary-only branch" >&2
  exit 1
fi

echo "Publish-pr scenario passed"

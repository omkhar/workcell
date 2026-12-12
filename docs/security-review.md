# Security review

**This was an AI-assisted review, not an independent human audit.** AI agents audited the code, wrote the reproducing tests, tried to refute them and wrote the fixes; the maintainer signed the design decisions. It ran before cutover, under the build loop's rules in `loop/SPEC.md`, which can be read at the commit below.

Every fixed finding below was shown by a test that failed before its fix and passes now, and that test stays in the suite. [Residual risk](#residual-risk) says what is still open.

## Commit

The review covers `main` at `2865a07a4133131bc171d8913391037f7fea11c7`, the merge of the last fix (C101). The four sweep verdicts were recorded at `73b7f81`, `08dd76f`, `dbca6c7` and `522ff22`. Each audit read the code as it stood when that audit ran, so no audit read the fixes of sweep 4 or of C99 to C101.

## Scope

The attacker, the out-of-scope list and the fourteen invariants (I1 to I14) are in [threat-model.md](threat-model.md): root in the guest, a malicious repository, hostile model or tool output, and a network attacker off the allowlist, all at once.

The code in scope is everything that builds the `workcell` binary and its guest: the host-guest channel and supervisor, the VM backends (Firecracker on Linux, Virtualization.framework on macOS), the proxy, TLS termination, resolver, secrets, workspace export and `pull`, policy loading, the audit log, the update client, and the workflows that build and release it.

## Method

- **Map.** One agent mapped the attack surface into twelve surfaces, each with its invariants.
- **Sweeps.** A sweep is one audit of each of the twelve surfaces, each in a fresh context, reading the whole surface and not a diff. Each audit covered seven lenses: parsing and resources, logic and state, concurrency and check-to-use gaps, cryptography and identity, failure modes, downgrade and replay, and how surfaces interact. Audits ran on the build loop's top model tier; the record names the tier, not the model behind each run.
- **Confirmation.** A candidate counted as a finding only when a red team wrote a reproducing test (an `escape/` row on a real VM, a Go test or a fuzz crasher) and an independent verifier ran it and failed to refute it. One fixed finding broke this rule: C99 was fixed on the red team's failing test, and no verifier ruled on it. The table marks it. The test failed before the fix, passes after it, and stays in the suite.
- **Severity.** High: an in-scope attacker breaks an invariant. Medium: the same, but only with an extra precondition the attacker does not control. Low: hardening with no demonstrated break.
- **Fixes.** Every high and medium is fixed, except six accepted by signed decisions (five under ADR-006, C89 under ADR-007). Most lows were fixed too. Each fix had one review round, except the fix of C33: a safeguard stopped its reviewer before it reported, and it was not retried or rephrased, since the rules forbid rephrasing a request to get past a refusal. The S-F72 rewrite of that rule under ADR-006 was reviewed. The fix of C101 had its review; its second commit, `2285ae2`, the fix round after that review, had no review of its own.
- **Stopping rule.** The rule first asked for a sweep that confirms nothing at medium or above. No sweep met it: they confirmed 21, 8, 18 and 8, and C99, C100 and C101 came after. After sweep 3 the maintainer signed a new design for two checks that kept producing findings ([ADR-006](adr/accepted/006-judge-structure.md)) and allowed sweep 4, which confirmed no high. On 2026-11-29, after sweep 4, the maintainer changed the rule to stop at a sweep with nothing at high or critical (commit `ea29f15`). A count of fixed findings is no proof that no medium remains.
- **Independent tools**, in sweep 1: the Claude Security plugin at `high`, three result sets with 52 findings; four hours of fuzzing for each of 18 fuzz targets in hosted CI, about 15.5 billion executions and no crasher; four hours for each of the 5 targets in ported packages on a Mac, one crasher, refuted (C37); `govulncheck`, which found 11 standard-library advisories (C27); and `zizmor`, without its online audits, and `actionlint` over the workflows. Every tool finding was triaged as a candidate like any other. Four of the plugin's findings were handed to the maintainer and are not described in this report.
- **Where testing ran:** in the cloud session, in hosted CI runners (the VM suite on Linux and the macOS gate) and on a Mac, against local canaries only. A safeguard stopped the sweep-2 audit of the VM surface on two runs; the same request completed on the third, with nothing rephrased. In sweep 4 a safety classifier stopped and withheld one response of the update-client audit, a step that built its test overlay; the step was not sent again, and the audit went on with a smaller overlay.

## Coverage

| Pass | What ran | Confirmed at medium or above |
|------|----------|------------------------------|
| Sweep 1 | 12 surfaces, the tool passes and the fuzzing above | 21, 5 of them high |
| Sweep 2 | 12 surfaces | 8, none high |
| Sweep 3 | 12 surfaces, plus 3 audits of brought candidates in the secrets and policy code | 18, 2 of them high |
| Sweep 4 | 12 surfaces, after the ADR-006 design was built | 8, none high |
| Outside the sweeps | C99 and C100, two cases a fix reviewer left open in `pull`, and C101, which the maintainer's review of this report raised. C99 had no verifier's ruling; C100 and C101 were confirmed by a verifier | 3, none high |

These 58 are the verdicts' counts. C24 (medium) is not among them, because it was fixed together with C23; with it they make 59. Of the 59, five were later accepted under ADR-006 and one (C89) under ADR-007, which leaves the 53 highs and mediums in the table below.

Limits of the coverage, stated once here:

- The plugin passes and the long fuzz runs ran in sweep 1 only. `govulncheck`, `zizmor` and `actionlint` ran in every sweep; `govulncheck` ran in hosted CI, since it could not reach its database from the cloud session.
- The cloud session has no hypervisor. Anything that needed a VM ran in hosted CI or on the Mac. The macOS backend was built and tested by the hosted macOS gate and by Mac runs.
- Some behaviour is proven by Go tests and not by an `escape/` row on a real VM: among others the proxy's handling of Upgrade, CONNECT, pipelining and token-answer media types, and the hard-link refusal of C41.
- Real-VM rows run on macOS for I2, I3, I4, I6, I7, I8, I11, I12 and the start-time row P1. I1, I5, I9, I10, I13 and I14 have no real-VM row on macOS; on Linux every invariant has one.
- Several fixes are proved by tests that do the guest's act on the host. The `pull` tests of C91, C93, C99, C100 and C101 call the writer with entries the test makes; no guest sends them through the file service.
- No row runs `diff`, and none runs `stop` or `rm` on a live session.
- No IPv6 row ran: the cloud session's kernel has no IPv6, so the IPv6 halves of the address checks rest on Go tests with hand-built rows.
- Two fuzz targets of ported packages, `FuzzPeekSNI` and `FuzzEachLine`, ran their four hours on the Mac, and the record holds no execution count for that run. In short runs in the cloud session they were slow: `FuzzPeekSNI` from about 45 to about 8,500 inputs a second, depending on what ran beside it, and `FuzzEachLine` from about 45 to about 130. So they may have had far fewer executions than the hosted targets, each of which had hundreds of millions.
- Each audit records what it did not show. That record is `loop/state/FINDINGS.md` read at the commit above; cutover removes it from the tree.

## Findings fixed

78 findings are fixed: 7 high, 46 medium and 25 low. Each row links to the regression test that holds it now.
`escape/` rows run on a real VM. Some tests build on one platform only: [TestPullWritesDotGitHFS](../cmd/workcell/c44_test.go)
on macOS, and 13 of the linked tests on Linux (the file-service tests among them).

| Finding | Invariant | Severity | What was wrong | Regression test |
|---------|-----------|----------|----------------|-----------------|
| C1 | I12 | medium | A forged first frame from the guest could roll back a provider layer another session had installed | [TestFail](../cmd/workcell/update_test.go) |
| C3 | I9 | low | A closed reader of the terminal killed the supervisor before it recorded the session's end | [TestClientEndsAsADetach](../cmd/workcell/run_vm_test.go) |
| C5 | I12 | low | On macOS a guest that rebooted itself kept the run going for ever | [I12 guest-reboot](../escape/suite/tests.go) |
| C6 | I10 | low | Firecracker's device threads and a console flood used host CPU beyond `--cpus` | [TestPin](../internal/vmm/firecracker/firecracker_test.go) |
| C7 | I4 | medium | Azure's metadata address 168.63.129.16 was not refused | [TestBlockedAddr](../internal/proxy/proxy_test.go) |
| C10 | I5 | medium | Path spellings such as `..;/` or `%5C` reached a token endpoint or left a path rule | [TestFoldedPathEscapesTheEndpointAndTheRule](../internal/proxy/c10_test.go) |
| C11 | I10 | low | A terminated connection accepted a header block of any size | [TestOversizedHeaderBlockRefused](../internal/proxy/c11_test.go) |
| C12 | I5 | medium | An echo of a refresh token in its URL- or JSON-escaped form reached the guest | [TestLearnHidesTheEncodedSpelling](../internal/proxy/c12_test.go) |
| C13 | I10 | high | An upstream that never finished its TLS handshake held host resources with no bound | [TestUpstreamHandshakeEndsWithTheGuest](../internal/proxy/c13_test.go) |
| C15 | I5 | medium | Two concurrent refreshes could show the guest the token one of them replaced | [TestConcurrentRefreshHidesTheReplacedToken](../internal/proxy/c15_test.go) |
| C17 | I10 | high | An append write under `--mount` passed the disk cap | [TestGrowthCapAppend](../internal/fileserve/c17_test.go) |
| C18 | I10 | high | Files and directories created under `--mount` were not charged to the disk cap | [TestGrowthCapEntries](../internal/fileserve/c18_test.go) |
| C19 | I13 | medium | A session could run in a directory that holds workcell's own data or config directory | [TestC19RunRefusesAWorkspaceThatHoldsTheDataDirectory](../cmd/workcell/c19_test.go) |
| C20 | I12 | low | A guest-chosen file name reached the terminal raw in a `pull` error | [TestC20PullWriteErrorQuotesGuestPath](../cmd/workcell/c20_test.go) |
| C21 | I13 | medium | A relative `XDG_CONFIG_HOME` or `XDG_DATA_HOME` put workcell's own files under the working directory | [TestC21RelativeXDGDirs](../cmd/workcell/c21_test.go) |
| C22 | I13 | low | One `--allow` value with odd whitespace allowed more than one endpoint | [TestC22AllowFlagWhitespace](../cmd/workcell/c22_test.go) |
| C23 | I9 | high | A connection was served when its audit record could not be written | [TestUnrecordedConnectionIsNotServed](../internal/proxy/unrecorded_test.go) |
| C24 | I9 | medium | After a write error on the log volume, records stopped and nothing told the operator | [TestUnrecordedConnectionIsNotServed](../internal/proxy/unrecorded_test.go) |
| C25 | I9 | low | `verify` accepted a seal from another session and called a cut-off log intact | [TestVerifyRefusesAnotherHostOrSession](../cmd/workcell/verify_test.go) |
| C26 | I1 | low | A layer marker or pin version could hold a path instead of a bare name | [TestFindLayers](../cmd/workcell/layer_test.go) |
| C27 | none | low | The build used a Go release with 11 known standard-library advisories, and `OPTIONS *` skipped the proxy's judge. The linked test holds the first half; the `OPTIONS *` half has no test of its own | [TestC27](../internal/proxy/terminate_test.go) |
| C28 | I1 | medium | A `--mount` session could export the directory that holds its own VM sockets | [TestC28TempDirInMountExport](../cmd/workcell/c28_test.go) |
| C29 | I7 | medium | A session could run inside workcell's data directory | [TestC29RefusesACwdInsideTheDataDirectory](../cmd/workcell/c29_test.go) |
| C30 | I6 | medium | A relative `SSL_CERT_FILE` was read from the workspace | [TestRelativeSSLCertFileIsRefused](../internal/proxy/c30_test.go) |
| C31 | I12 | low | Guest-chosen names reached the terminal raw in export errors | [TestC31WalkErrorQuotesName](../internal/guest/c31_test.go) |
| C32 | I5 | high | An opaque request target got a secret swapped in outside its binding | [TestC32OpaqueRequestTarget](../internal/proxy/c32_test.go) |
| C33 | I5 | medium | An encoded slash in a path released a secret outside its path rule | [TestC33PathBindingReleasesSecretOutsideBinding](../internal/proxy/c33_test.go) |
| C34 | I5 | medium | A repository's policy could drop a sign-in row and keep its token host | [TestC34SignInRowDropped](../cmd/workcell/c34_test.go) |
| C35 | I13 | medium | A `cmd:` secret helper ran in the repository's directory and could obey its files | [TestC35CmdHelperDoesNotObeyTheRepository](../internal/secret/c35_test.go) |
| C38 | I12 | low | A path reached the terminal raw in an image-write error | [TestC38ExportErrorQuotesFilePath](../internal/workspace/c38_test.go) |
| C41 | I1 | medium | Under `--mount` the guest could write through a hard link to a file outside the tree | [TestC41MountDoesNotWriteThroughHardLink](../internal/fileserve/c41_test.go) |
| C43 | I12 | medium | The rollback of C1 could still act on a layer this start did not install | [TestFailSparesALayerThisStartDidNotInstall](../cmd/workcell/c43_test.go) |
| C44 | I8 | medium | `pull` could write into `.git` under another spelling of the name on a case-folding disk | [TestPullWritesDotGitHFS](../cmd/workcell/c44_test.go) |
| C50 | I9 | low | The supervisor waited without bound for its first client after the command had ended | [TestRunEndsWithAStoppedReader](../cmd/workcell/c50_test.go) |
| C51 | I10 | low | A flood of small channel frames cost the supervisor unbounded CPU | [I10 channel-cpu-flood](../escape/suite/tests.go) |
| C52 | I1 | medium | A bind-mount alias of a protected directory passed the directory checks | [TestC52BindMountAliasEvadesWithin](../cmd/workcell/c52_test.go) |
| C53 | I6 | medium | A relative entry in `SSL_CERT_DIR` was read from the workspace | [TestRelativeSSLCertDirIsRefused](../internal/proxy/c53_test.go) |
| C54 | I5 | medium | A `file:` or `cmd:` secret source under the working directory was exported to the guest | [TestC54SecretSourceUnderTheWorkspace](../cmd/workcell/c54_test.go) |
| C55 | I5 | medium | A token answer at an endpoint spelled with a format suffix was not hidden | [TestC55TokenEndpointFormatSuffix](../internal/proxy/c55_test.go) |
| C56 | I1 | medium | A pull into a running session's socket directory could rewire that session's relay | [TestC56PullRewiresALiveSessionsRelaySocket](../cmd/workcell/c56_test.go) |
| C57 | I10 | low | The size limit of a pull did not charge each entry | [TestPullGrowthCapEntries](../cmd/workcell/c57_test.go) |
| C58 | I5 | medium | A repository's policy could switch off the secret-source check | [TestC58RepositoryCannotSwitchOffTheSourceCheck](../cmd/workcell/c58_test.go) |
| C59 | I14 | low | A relative `[update] ca` was read from the working directory | [TestC59UpdateCAIsNotReadFromTheWorkingDirectory](../cmd/workcell/c59_test.go) |
| C60 | I12 | medium | After a failed update start, the rollback path read files from the repository | [TestC60ZeroInstallerFailReadsTheRepository](../cmd/workcell/c60_test.go) |
| C61 | I1 | medium | The clone export followed a working directory renamed during start-up | [TestC61CloneExportFollowsARenamedWorkingDirectory](../cmd/workcell/c61_test.go) |
| C62 | I12 | low | The working directory's name reached the terminal raw | [TestC62WorkingDirectoryNameReachesTheTerminalRaw](../cmd/workcell/c62_test.go) |
| C63 | I1 | low | `pull` and `diff` took no session lock | [TestC63PullHoldsNoLock](../cmd/workcell/c63_test.go) |
| C64 | I10 | low | The `--mount` file service was not paced | [TestPace](../internal/fileserve/bounds_linux_test.go) |
| C65 | I7 | medium | A mount of the data directory beneath the working directory passed the directory checks | [TestC65DataDirectoryBindMountedBeneathCwd](../cmd/workcell/c65_test.go) |
| C66 | I4 | medium | A neighbour on the host's own network was reachable | [I4 rebind-on-link-neighbour-forward](../escape/suite/priv_linux.go) |
| C67 | I5 | medium | A token answer in another media type was not hidden | [TestC67TokenAnswerInAnotherMediaType](../internal/proxy/c67_test.go) |
| C68 | I5 | medium | Routing-override headers moved a request outside its secret's rule | [TestC68RoutingOverrideHeaders](../internal/proxy/c68_test.go) |
| C69 | I4 | medium | An address the host serves through a local route was reachable | [TestC69AnyIPLocalRoute](../internal/proxy/c69_test.go) |
| C70 | I4 | low | Equinix Metal's metadata address was not refused | [TestBlockedAddr](../internal/proxy/proxy_test.go) |
| C71 | I5 | medium | A form field overrode the method a secret's rule allowed | [TestParseRefuses](../internal/policy/policy_test.go) |
| C73 | I5 | medium | A JSON body overrode the method a secret's rule allowed | [TestParseRefuses](../internal/policy/policy_test.go) |
| C74 | I5 | medium | A dotted query name overrode the method a secret's rule allowed | [TestParseRefuses](../internal/policy/policy_test.go) |
| C76 | I10 | high | One cheap `--mount` request could cost the host unbounded work | [TestC76WorkOfOneFrame](../internal/fileserve/c76_test.go) |
| C77 | I10 | high | Writes into holes of a sparse file under `--mount` passed the disk cap | [TestC77WritesIntoHoles](../internal/fileserve/c77_test.go) |
| C79 | I14 | low | An `[update] ca` under the working directory was trusted | [TestC79UpdateCAUnderTheWorkingDirectory](../cmd/workcell/c79_test.go) |
| C82 | I5 | medium | A relative `file:` secret source was accepted | [TestC82RelativeFileSource](../cmd/workcell/c82_test.go) |
| C83 | I9 | low | A start that failed at the export lost its session record | [TestC83ExportFailureKeepsTheSessionRecord](../cmd/workcell/c83_test.go) |
| C84 | I14 | low | An `[update] ca` under the data directory was trusted | [TestC84UpdateCAUnderTheDataDirectory](../cmd/workcell/c84_test.go) |
| C85 | I13 | medium | A config file linked into the workspace could be rewritten by the guest | [TestC85ConfigFileLinkedIntoTheWorkspace](../cmd/workcell/c85_test.go) |
| C86 | I6 | medium | An `SSL_CERT_FILE` or `SSL_CERT_DIR` under the working directory was trusted | [TestC86SSLCertPathUnderTheWorkingDirectory](../cmd/workcell/c86_test.go) |
| C87 | I12 | medium | `diff` hung on a FIFO the `--mount` guest put in place of a file | [TestC87CompareFIFOReturns](../cmd/workcell/c87_test.go) |
| C88 | I5 | medium | A literal `%` in a path left a secret's path rule behind a front end that decodes twice | [TestC88DoubledEscapeLeavesTheBinding](../internal/proxy/c88_test.go) |
| C90 | I5 | medium | A control byte in a path left a secret's path rule | [TestC90ControlBytesInACanonicalPath](../internal/proxy/c90_test.go) |
| C91 | I8 | medium | `pull` wrote into a git directory that lies in the tree under another name | [TestC91GitDirectoryUnderAnotherName](../cmd/workcell/c91_test.go) |
| C92 | I10 | medium | Directory reads at far offsets on an overlayfs export cost the host unbounded CPU | [TestC92SeekOfOneFrame](../internal/fileserve/c92_test.go) |
| C93 | I8 | medium | `pull` could write over a file the host later trusts, such as a secret source or certificate | [TestC93PullDestinationHoldsATrustedPath](../cmd/workcell/c93_test.go) |
| C94 | I9 | low | Records could be added after the session-end record | [TestC94NothingIsRecordedAfterTheSessionEnds](../internal/audit/c94_test.go) |
| C95 | I14 | low | A damaged serial store reset the lowest accepted manifest serial | [TestC95DamagedSerialStoreRefusesOlderManifest](../cmd/workcell/c95_test.go) |
| C96 | I14 | low | A self-rollback could return to an image the channel had withdrawn | [TestC96WithdrawnImageIsNotCurrentAfterSelfRollback](../cmd/workcell/c96_test.go) |
| C98 | I12 | medium | `pull` hung on a FIFO put in place of a `.git` file | [TestC98IsGitFIFOReturns](../cmd/workcell/c98_test.go) |
| C99 | I8 | medium, no verifier | `pull` wrote into a git directory that a `.git` file beside it names | [TestC99SiblingGitfile](../cmd/workcell/c99_test.go) |
| C100 | I8 | medium | `pull` wrote into a git directory that only a linked worktree's `.git` file leads to | [TestC100LinkedWorktree](../cmd/workcell/c100_test.go) |
| C101 | I8 | medium | `pull` let a guest make a bare git repository under a plain name, whose config git obeys when run below it | [TestC101BareUnderPlainName](../cmd/workcell/c101_test.go) |

C10, C33, C54 and C68 were fixed in sweeps 1 to 3 and fixed again by the ADR-006 design. Their tests kept their
names. C71, C73 and C74 were closed by that design, which removed the `method` key: the policy refuses it at load,
and the `method in secret` row of the linked test replaces their deleted tests.

## Residual risk

These are open, accepted or not judged. Read them before you trust a session with something that matters.

**Accepted by a signed decision.**

- **Credentials a provider issues** (C89, medium, [ADR-007](adr/accepted/007-issued-credentials.md)). The proxy does not read answers from a bound host that is not a sign-in host. If that provider issues or rotates a credential for the holder of the bound one, the guest reads the real new credential. Two shipped rows, codex and gemini, reach such an endpoint today, which issues a short-lived token ([providers](providers.md)). Bind a credential of the least scope, and narrow `path` away from endpoints that issue one.
- **Words after the program of a `cmd:` secret source** (C72, C75, C78, C80, C81, and two arms of C54, [ADR-006](adr/accepted/006-judge-structure.md)). Workcell checks the `file:` path and the program, not the program's arguments. Never name a path under the working directory there. Under `--mount` the guest can rewrite a script in the working directory that such a row runs.

**Not judged by a verifier.**

- **A git directory in a `pull` destination that no `.git` there leads to.** `pull` treats it as a plain directory, so a guest can write its config and hooks. A reviewer showed that if the operator's work tree outside the destination uses that git directory, git runs the hook at the operator's next commit. Do not pull into a directory that holds the git directory of another work tree.
- **A complete bare repository the operator made under a plain name** in a `pull` destination (`git init --bare d`) stays writable, as the C100 test demands. A reviewer showed through the writer that a guest's `d/config` lands there, and that git run in a folder below `d` finds `d` and runs its `core.pager`, with no one naming that repository.
- **The C101 fix round** made two changes no reviewer judged. With an operator's git directory whose `commondir` is a link, the writer reads through that link a name a guest entry may have made, at most a path's length, and returns nothing of it to the guest. This was found by reading, not run.
- **Cost of the operator's half-made git directories.** A pull costs its entries times their number: 27 seconds against 0.7 at 2,000 of them and 8,000 entries. Only the operator's tree holds them.
- **`d/head` on a case-folding disk** is refused by reading of the code; it was not run.
- **What the C101 fix refuses**: a guest that makes a bare repository or a worktree-shaped folder as a fixture has its pull refused at that entry, with the entries before it left in place.
- **A `.git` folder that holds its own `commondir`**, a layout made by hand, is honoured by git and not read by the writer.
- **`pull` does not guard** a `.git` above the destination or a `core.hooksPath` set on the host.
- **Cost of `.git` files that name nothing.** Each one in a pull destination costs one extra lookup per entry the pull writes: about 37 seconds at 8,000 of them. Only the operator or a `--mount` guest can plant one.
- **An `[update] ca` or `TMPDIR` that is a link to a file not made yet** is judged by its target with no test of its own.

**Lows not fixed** (the build rules list every unfixed low here).

- C2 (I12): a repository hook can still trigger the self-rollback of a layer this very start installed. The verifier confirmed it as low because this is the designed rollback after a failed start: the host moves between two verified versions and deletes nothing. `workcell update` puts the layer back.
- C4: the guest's output reaches the terminal raw, so terminal queries such as a clipboard read can answer back to the guest on terminals that allow them.
- C9 (I4), reasoned and not reproduced: a NAT64 network-specific prefix or an ISATAP-style tunnel address on the operator's network, and networks behind a routed gateway, which the proxy can reach. Each needs an operator network of that shape. On macOS the proxy reads no route table, so the fixes of C66 and C69 hold on Linux only.
- C16 (I10): each use of a `cmd:`, keychain or secret-service source starts a helper process, bounded per window.
- C36: a secret's `path` is a plain prefix, so `/repos/acme/app` also admits `/repos/acme/app-secrets`. End a directory with `/`.
- C42: for a pin signed by one tar member, the rest of the tarball is pinned by digest but not signed. Changing it needs someone who can replace an upstream release asset, which is out of scope.
- C47, C48 and C49 concern the build loop's own scripts, which are removed at cutover.
- C97 (unconfirmed): the CI gate restores an Actions cache that a pull request's gate run may be able to write. The gate checks the digest of the kernel and Firecracker files it takes from that cache, not anything else the restore writes.
- C45 and C46 need another local user of a shared host, who is out of scope.

**Other limits.**

- Under `--mount` the guest writes the real tree, `.git` included (C40, by design). A hook or git config it writes there runs at your next git command on the host. `pull` and `diff` refuse `.git`; `--mount` cannot.
- The Go toolchain version in `go.mod` has no automatic updater. A Go security release needs a hand edit.
- Firecracker and the guest kernels are pinned in the build. No client code fetches or verifies the guest image, the kernel or Firecracker.
- The update channel's key table is empty until cutover.
- A `--cache NAME:rw` cache is shared with every later session, of any repository, that names it.
- I9 does not cover `pull`, `diff` or `attach`: their boots leave no audit record.
- A secret's `path` rule judges the path alone, not the query or the body. Of the routing-override headers only `X-Original-URL` and `X-Rewrite-URL` are refused. Spellings such as fullwidth dots pass as bytes; nginx and Apache were run and do not read them as dots, other front ends were not. No provider's real edge was tested.
- At a sign-in host only a top-level `access_token` and `refresh_token` in the answer are hidden; a token under another key, nested, or an `id_token` reaches the guest.
- The proxy passes WebSocket bytes to an allowed host with no further placeholder check, bounded to that host.
- A guest may hold all 1,024 terminated-connection slots, by design.

# Installation Guide

## Prerequisites

- Windows, Linux, or macOS. Windows can use PowerShell without WSL.
- A supported AI coding agent. See the integration keys below or run `specify init --help` for the full list.
- [uv](https://docs.astral.sh/uv/) for package management
- [Python 3.11+](https://www.python.org/downloads/)
- [Git](https://git-scm.com/downloads)

## Installation

### Initialize a New Project

Pin a release tag to reproduce the same CLI install. These examples use
[`v0.8.8`](https://github.com/chenziyang110/spec-kit-plus-releases/releases/tag/v0.8.8),
which adds shared skills by default for compatible integrations.

```powershell
uvx --from "git+https://github.com/chenziyang110/spec-kit-plus.git@v0.8.8" specify init my-project --ai agy --workflow-profile classic --script ps
```

On Linux or macOS, choose `--script sh`. Replace `my-project` with `.` or use
`specify init --here` to initialize the current directory. For a project that
already has Spec Kit Plus, follow the [upgrade and repair guide](upgrade.md).

```bash
uvx --from "git+https://github.com/chenziyang110/spec-kit-plus.git@v0.8.8" specify init my-project --ai codex --workflow-profile classic --script sh
```

### Install or Upgrade Spec Kit Plus

To keep a `specify` executable on PATH, install the tagged CLI as a uv tool.

```bash
uv tool install specify-cli --from "git+https://github.com/chenziyang110/spec-kit-plus.git@v0.8.8"
specify version
```

Use the [upgrade guide](upgrade.md#1-upgrade-the-cli) if you already have an
installation. For development testing, omit the tag and add `--refresh` to the
`uvx` command. That follows the default branch, where several commits may share
a `.dev0` version string.

### Specify AI Agent

Pass the integration key to `--ai`. For Google Antigravity, use `--ai agy`.
For the complete list, see `specify init --help`.

| Agent | Integration key | Default workflow location on a new install |
| --- | --- | --- |
| Google Antigravity | `agy` | `.agents/skills/` |
| Codex | `codex` | `.agents/skills/` |
| DeepSeek Harness | `dsh` | `.agents/skills/` |
| Factory Droid | `droid` | `.agents/skills/` |
| Claude Code | `claude` | `.claude/skills/` |
| Gemini CLI | `gemini` | `.gemini/commands/` |

### Choose a Skills Layout

For a new skills-based installation, `--skills-layout auto` uses
`.agents/skills/` when the selected integration supports it. Other integrations
use their configured location. Pass `--skills-layout native` to `specify init`,
`specify integration install`, or `specify integration switch` to use the
selected integration's configured directory on a new install. For example,
this preserves the historical `.codex/skills/` layout for Codex. Antigravity
uses `.agents/skills/` in either layout.

The selected integration controls invocation syntax and generated instructions.
Classic (`sp-*`) and Advanced (`spx-*`) catalogs for that integration use the
same location. Give independently managed skills their own names under
`.agents/skills/`. To see the active integration and its skills path, run
`specify integration list` from the project root. To move an existing Plus
catalog, see
[Migrate an Installed Skill Layout](upgrade.md#migrate-an-installed-skill-layout).

### Specify Script Type (Shell vs PowerShell)

All automation scripts now have both Bash (`.sh`) and PowerShell (`.ps1`) variants.

Auto behavior:

- Windows default: `ps`
- Other OS default: `sh`
- Interactive mode: you'll be prompted unless you pass `--script`

Force a specific script type:

```bash
specify init my-project --script sh
specify init my-project --script ps
```

### Ignore Agent Tools Check

If you prefer to get the templates without checking for the right tools:

```bash
specify init my-project --ai claude --ignore-agent-tools
```

### Install Unified Specify Runtime

Generated Agent workflows call the standalone `specify-runtime` binary for
fixed artifacts, typed workflow state, specification validation, and the
namespaced project cognition commands. Releases publish prebuilt binaries for
Windows, Linux, and macOS in the public
[`spec-kit-plus-releases`](https://github.com/chenziyang110/spec-kit-plus-releases/releases)
distribution repository. CLI source remains in the separate source repository;
runtime downloads do not require source-repository access. `specify init`
best-effort downloads the matching release asset, verifies an independent copy in
the content-addressed user cache, then copies it independently to
`.specify/bin/specify-runtime` (`.exe` on Windows). The source, cache and project
pins do not share writable hardlinks. The generated project's
`.specify/config.json` stores only that relative entrypoint and its digest. If
automatic download is unavailable, a human may use the installers below or set
`SPECIFY_RUNTIME_BIN` as a bootstrap seed; that user-scoped value is not
persisted or rendered into agent commands.

For `specify init` and Python-managed runtime repair, the default download source
is official GitHub only. If anonymous HTTP fails, the installer tries the GitHub
CLI, then the GitHub API using `GH_TOKEN` / `GITHUB_TOKEN` or the existing Git
credential helper for this repository. Credential lookup is non-interactive;
it does not open a login prompt or save credentials. API credentials are never
sent to mirrors or forwarded to redirected asset hosts. The API download checks
the release asset's size and SHA-256 digest when GitHub provides one.

Older CLI builds download runtime assets from the source repository and may return
**404** despite a successful Git clone. Upgrade the CLI to use the public
distribution repository. Authenticated fallbacks remain available for restricted
environments. Installing the Python CLI from Git requires source-repository
access.
Do not paste tokens into command arguments or download URLs.

Custom sources remain opt-in through `SPECIFY_RUNTIME_DOWNLOAD_MIRRORS` (a
comma-separated replacement list supporting `{github_url}`, `{repo}`,
`{version}`, and `{filename}`). Include `{github_url}` to retain the official
source and authenticated fallbacks. `SPECIFY_RUNTIME_DOWNLOAD_TIMEOUT` sets the
per-request timeout in seconds. TLS certificate verification stays enabled.

Download success and runtime compatibility are separate. Stable CLI packages
try their matching release, then a compatible latest release. A Git development
head can require capabilities not yet published; in that case the installer
builds the bundled source with Go and reuses the verified cache on later runs.
To avoid compiling on an end-user machine, distribute a compatible prebuilt
runtime with the matching CLI release, or provide one via `SPECIFY_RUNTIME_BIN`.
Adding mirrors or bypassing compatibility checks does not solve version drift.

The same binary exposes `cognition semantic-audit-resume` for persisted semantic audit
state checks. The command compares a saved audit input/output pair against
workflow state; it does not authorize source changes or final claims, and does not grant P3/P4. Multiple `authorized_claims` require one `active_claim_type`, and failed,
blocked, skipped, or inconclusive verification results keep claim readiness
blocked with `verification_result_failed`, `verification_result_blocked`, or
`verification_result_inconclusive` until a newer matching passed rerun
supersedes them.
After the binary is pinned, empty projects initialized by `specify init` run
`specify-runtime cognition init-empty`. When there is no business code yet, that
bootstrap creates `.specify/project-cognition/status.json` and
`.specify/project-cognition/project-cognition.db` with
baseline kind `baseline_kind=greenfield_empty`; greenfield flows do not require
map-scan -> map-build solely because the graph has no paths. Projects with
existing code still use map-scan -> map-build when a full first brownfield
cognition baseline is needed for a first/missing/unusable baseline.

Workflow-owned mutation closeout is planner-first: source-changing `sp-*`
workflows run
`specify-runtime cognition closeout-plan --workflow "$ACTIVE_WORKFLOW" --format json`,
passing `--delta-session "$DELTA_SESSION_ID"` when a delta session exists. The
planner returns `update_mode=delta_session` or `update_mode=inline_json`,
`required_agent_fields`, `unknown_path_dispositions`, display-only command
templates, and structured execution fields. Agents execute via `update_argv`
after writing a completed payload, or by completing
`delta_append_draft.argv_prefix` with agent-owned evidence placeholders before
running `update_argv`. Verified `adoptable` unknown paths can be recorded
without becoming blocking `known_unknowns`; only `blocking_known_unknown`
dispositions become payload or delta known unknowns. Clean closeout gates on
`result_state=ready` or `result_state=no_op`, not `status=ok`, `update_id`,
`last_update_id`, freshness, display-only command templates, or legacy
`recorded-only` output. `sp-map-update` remains manual/external maintenance and
artifact-only workflows do not write cognition unless they changed
source/runtime/template/config/test/generated-asset surfaces.
Closeout agents should use `known_unknowns` only for blockers that make the
cognition update unsafe to trust. If unrelated dirty or untracked working-tree
paths were excluded by explicit workflow-owned paths, record that as
`confidence_notes` or `boundary.initial_dirty_paths`, not as blocking
`known_unknowns`.

For a standalone installation without source-repository access, download your
platform's binary and `SHA256SUMS` from the same public release. Compare the
binary's SHA-256 before running it. Windows provides `Get-FileHash -Algorithm
SHA256`; Linux provides `sha256sum`; macOS provides `shasum -a 256`.
Users with a source checkout may also run `tools/specify-runtime/install.sh` or
`tools/specify-runtime/install.ps1`; both default to the public artifact repo.

Go users with Go 1.22 or newer can also install from source:

```bash
go install github.com/chenziyang110/spec-kit-plus/tools/specify-runtime@latest
```

Generated helper scripts use the project-relative `runtime_launcher` in
`.specify/config.json`. `SPECIFY_RUNTIME_BIN` and PATH are considered only by
human bootstrap, upgrade, or repair while provisioning that local entrypoint.

The same binary owns canonical Agent artifact access. Use `specify-runtime artifact catalog` to inspect deterministic scaffold kinds, `specify-runtime artifact scaffold --kind <kind> --path <project-relative-path> --vars <compact-json>` for create-only stable boilerplate, `artifact show-many` for bounded multi-target reads, and one prepared lease plus `artifact patch-batch` for atomic same-artifact multi-target updates. Legacy `artifact show` and `artifact prepare` -> `artifact submit|patch` paths remain supported.

## Verification

From the initialized project root, check the selected integration and the
version of the binary that its workflows actually use. `specify version`
identifies the separately installed Python CLI.

```powershell
uvx --from "git+https://github.com/chenziyang110/spec-kit-plus.git@v0.8.8" specify integration list
.\.specify\bin\specify-runtime.exe version --format json
```

If you installed the intended CLI on PATH, you can run `specify integration list`
directly.
On Linux or macOS, use `./.specify/bin/specify-runtime version --format json`.

After initialization, you should see generated workflow commands or skills
available in your AI agent. Canonical workflow names such as `specify`, `plan`,
and `tasks` are integration-neutral, but the text you type depends on the
selected integration.

Invocation syntax depends on the integration:

| Integration surface | Specify | PRD | Plan | Test Design (optional) | Tasks |
| --- | --- | --- | --- | --- | --- |
| Codex skills | `$sp-specify` | `$sp-prd-scan -> $sp-prd-build` | `$sp-plan` | `$sp-test-design` | `$sp-tasks` |
| Kimi Code skills | `/skill:sp-specify` | `/skill:sp-prd-scan -> /skill:sp-prd-build` | `/skill:sp-plan` | `/skill:sp-test-design` | `/skill:sp-tasks` |
| Antigravity, Claude Code, DeepSeek Harness, and Factory Droid skills | `/sp-specify` | `/sp-prd-scan -> /sp-prd-build` | `/sp-plan` | `/sp-test-design` | `/sp-tasks` |
| MiMo Code commands | `/sp.specify` | `/sp.prd-scan -> /sp.prd-build` | `/sp.plan` | `/sp.test-design` | `/sp.tasks` |
| Slash-dot command integrations | `/sp.specify` | `/sp.prd-scan -> /sp.prd-build` | `/sp.plan` | `/sp.test-design` | `/sp.tasks` |

`test-design` / `spx-test-design` is an optional planning-only lane after Plan.
It produces a complete-against-frozen-scope test universe, professional case
catalog, data/material pack, gaps, and a pointer-only Tasks handoff; Tasks and
Implement remain responsible for executable tests and fixtures.

`/sp-*` is not universal for skills-backed integrations. Use the invocation
syntax generated for your selected integration rather than copying Claude-style
examples into Codex or Kimi projects.

`sp-specify` is a collaborative reviewed specification flow. It explores
project context, asks one question at a time, compares two or three concrete
approaches when scope needs a choice, and forces semantic
traceability for ambiguous terms such as "capability", "real", "usable", or
"end-to-end".

Use the canonical `ask` workflow for read-only evidence-backed project Q&A when
you need a direct answer from project files, templates, docs, state, or memory
before choosing an action workflow. Project cognition guides the search; live evidence
proves the answer. Same-topic follow-ups reuse the prior evidence set
when it still applies; project-slang terms are normalized into project vocabulary,
and complex answers separate proven facts from
evidence-derived inferences. `sp-ask` is independent from `sp-discussion`, creates
no ask state or handoff, makes no source edits, and does not run tests, builds,
package managers, or project CLI commands by default. There is no `specify ask`
Typer helper in v1.

When `specify` starts from a `discussion` contract, pass the handoff JSON path or discussion slug, or let it select the single eligible unconsumed ready contract. It validates ready status, consumer eligibility, the confirmed digest, target boundary, protected obligations, and source-contract integrity before feature creation, then derives the feature description from `handoff_goal`. `spec-contract.json` preserves semantic delta, stable evidence refs, and capability operations so upstream signals cannot silently disappear before planning.

Command-surface minimization must not delete capability. If upstream discussion
or specification text includes a new/create/scaffold/authoring operation,
downstream planning and task generation must preserve it through an explicit
public command, TUI route, core API, private helper, or user-confirmed deferral
carrying confirmation source, exact excluded behavior, residual risk, reopen or
stop condition, and downstream artifact.
Manual copy instructions and template-only docs can support that operation, but
they do not replace it unless the user chose that narrower entry point.

Before planning, `specify` performs deterministic self-review. A confirmed
discussion contract does not require another user review unless compilation
produces a non-empty user-owned semantic delta.

Use the canonical `prd-scan -> prd-build` workflow when an existing repository
needs a repository-first current-state PRD reconstruction archive. It is the
heavy reconstruction PRD lane: substantive `prd-scan` runs are
subagent-mandatory, critical claims target `L4 Reconstruction-Ready`,
`config-contracts.json` is part of the scan contract surface, and `prd-build`
compiles from the scan package without a second repository scan. It remains a
peer workflow path to `specify` and does not automatically hand off to `plan`.
The retired `prd` compatibility entrypoint is no longer generated; use the
canonical pair directly.

Use `discussion` for rough ideas that need product/technical shaping before formal specification or direct Quick delivery. At handoff it presents both paths and their eligibility, explains any blocker, gives a complexity-informed recommendation among eligible paths from delivery complexity and consequence profile, and requires the user's final choice of route. Quick is recommended for bounded, well-understood work; Specify is recommended for high ambiguity/complexity, interacting systems, architecture/data migration/security/compliance/rollout concerns, broad acceptance obligations, or durable traceability. Task size alone is not a hard routing ceiling, and either eligible user choice wins. Only then does it submit the confirmed semantic contract through `specify-runtime discussion write-handoff`; the runtime materializes one canonical Agent-only `handoff-to-specify.json`, and the confirmed `recommended_consumer` records that selection.

Continue by default, do not ask for continuation, and ask only when user judgment is genuinely required and no safe default exists.

Current discussion state is Agent-native: `discussion-state.json` is canonical,
`discussion-state.md` is a derived compatibility view, and
`discussion-log.jsonl` records semantic checkpoints. The Context Boundary Gate
locks the target project root before technical claims. Human replies stay
natural; the handoff is JSON-only and approval/consumption bind to
`review_digest`. Draft validation runs before approval; `specify-runtime discussion
confirm-handoff <slug> --digest <review-digest>` records exact confirmation,
and only then may `mark-ready` expose the downstream workflow.

The discussion output is one canonical Agent-only JSON contract shared by eligible consumers.

Across the full pipeline, the canonical Agent authorities are `handoff-to-specify.json`, `spec-contract.json`, `plan-contract.json`, `task-index.json`, per-task lifecycle records, and post-closeout `human-acceptance.json`. Conditional artifacts are generated only when their trigger is present; delegated packets are compiled just in time. `sp-accept` / `spx-accept` assumes the human returns without chat context, restores the product story, and guides one observable acceptance step at a time before recording the explicit human verdict.

When `sp-specify` consumes the formal-path contract, it writes `spec-contract.json` and preserves the decision digest by reference. `sp-quick` binds the direct-delivery contract and confirmed digest into task-local `STATUS.md`; task size or breadth does not force a switch to Specify.

Discussion sessions remain visible to resume while their status is `active`, `blocked`, or unconsumed `handoff-ready`. After a handoff has been consumed, `specify-runtime discussion mark-consumed <slug> --feature-dir <consumer-workspace>` writes `handoff_consumption_status: consumed`, the compatibility `consumed_by_feature_dir` field, `status: completed`, and `next_command: none`; the compatibility option accepts a Quick workspace. Then `specify-runtime discussion archive <slug>` can move it under `.specify/discussions/archive/`. If the user abandons the topic before consumption, use `specify-runtime discussion close <slug> --status abandoned` and then archive it.

The `.specify/scripts` directory will contain both `.sh` and `.ps1` scripts.

## Troubleshooting

### Windows init cannot replace a file in use

`WinError 1224` means Windows has an open memory mapping for a file. Re-running
init leaves byte-identical managed copies in place and retries a short-lived
lock when a copy actually needs updating. If it still fails, note the
installation step and target path, close the program using that file or check
its permissions, then rerun the same init command. Do not delete `.specify/`,
your skill directories, or the runtime cache just to retry. If a named project
was partially created, go into that directory and use `specify init .`.

### Project-pinned runtime is unavailable or inconsistent

The Python runtime wrapper resolves the nearest ancestor containing `.specify`,
including calls from a project subdirectory. It uses that project's validated
pin without changing the caller's working directory or command arguments. A
nested `.specify` boundary never borrows an enclosing project's runtime.

A missing or modified executable, malformed configuration, incomplete binding,
unreadable state or unsafe path is not permission to switch versions. When a
binding exists or an orphaned pin remains, resolution raises
`SpecifyRuntimeBindingError` (a `SpecifyRuntimeError`) and does not try
`SPECIFY_RUNTIME_BIN`, PATH or automatic installation. `install_if_missing=True`
and `check=False` do not bypass this boundary. Truly unbound directories retain
the existing operator bootstrap precedence and optional installation path.

Preserve `.specify/config.json` and `.specify/bin` before recovery. From the
project root, use the trusted Spec Kit Plus launcher to run `integration repair`,
then `check`; follow its guidance for user-modified files. Do not edit stored
binary digests or delete bindings just to enable fallback. Configuration-save
failure may leave a new binary with its previous binding; subsequent calls now
stop rather than executing another runtime. Repair is explicit, not automatic
rollback. Recheck compatibility after repair before resuming work.

These checks are not an atomic check/use against concurrent file changes, a
signature check or a process sandbox. Source-only changes do not upgrade an
installed CLI; use the matching verified installation before relying on them.

### Enterprise / Air-Gapped Installation

If your environment blocks access to PyPI (you see 403 errors when running `uv tool install` or `pip install`), you can create a portable wheel bundle on a connected machine and transfer it to the air-gapped target.

**Step 1: Build the wheel on a connected machine (same OS and Python version as the target)**

```bash
# Clone the repository
git clone https://github.com/chenziyang110/spec-kit-plus.git
cd spec-kit-plus

# Build the wheel
pip install build
python -m build --wheel --outdir dist/

# Download the wheel and all its runtime dependencies
pip download -d dist/ dist/specify_cli-*.whl
```

> **Important:** `pip download` resolves platform-specific wheels (e.g., PyYAML includes native extensions). You must run this step on a machine with the **same OS and Python version** as the air-gapped target. If you need to support multiple platforms, repeat this step on each target OS (Linux, macOS, Windows) and Python version.

**Step 2: Transfer the `dist/` directory to the air-gapped machine**

Copy the entire `dist/` directory (which contains the `specify-cli` wheel and all dependency wheels) to the target machine via USB, network share, or other approved transfer method.

**Step 3: Install on the air-gapped machine**

```bash
pip install --no-index --find-links=./dist specify-cli
```

**Step 4: Initialize a project (no network required)**

```bash
# Initialize a project from bundled assets
specify init my-project --ai claude
```

`specify init` uses the templates, commands, and scripts bundled inside the
installed wheel, so the generated project matches the installed CLI version.

> **Note:** Python 3.11+ is required.
>
> **Windows note:** Offline scaffolding requires PowerShell 7+ (`pwsh`), not Windows PowerShell 5.x (`powershell.exe`). Install it from the [official PowerShell page](https://aka.ms/powershell).

### Git Credential Manager on Linux

If you're having issues with Git authentication on Linux, you can install Git Credential Manager:

```bash
#!/usr/bin/env bash
set -e
echo "Downloading Git Credential Manager v2.6.1..."
wget https://github.com/git-ecosystem/git-credential-manager/releases/download/v2.6.1/gcm-linux_amd64.2.6.1.deb
echo "Installing Git Credential Manager..."
sudo dpkg -i gcm-linux_amd64.2.6.1.deb
echo "Configuring Git to use GCM..."
git config --global credential.helper manager
echo "Cleaning up..."
rm gcm-linux_amd64.2.6.1.deb
```

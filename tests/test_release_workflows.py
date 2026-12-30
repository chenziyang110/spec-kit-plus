from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def test_release_workflow_uploads_unified_runtime_binaries():
    content = (ROOT / ".github" / "workflows" / "release.yml").read_text(
        encoding="utf-8"
    )

    assert "workflow_dispatch:" in content
    assert "PUBLIC_RELEASES_REPO: chenziyang110/spec-kit-plus-releases" in content
    assert "contents: read" in content
    assert "persist-credentials: false" in content
    assert (
        "ref: ${{ github.event_name == 'workflow_dispatch' && inputs.tag || github.ref }}"
        in content
    )
    assert 'build_tool "specify-runtime" "tools/specify-runtime"' in content
    assert '-o "../../dist/release-tools/${tool}-${goos}-${goarch}${ext}" .' in content
    assert "--assets-dir dist/release-tools" in content
    assert '--target-repo "${{ env.PUBLIC_RELEASES_REPO }}"' in content
    assert "--token-env PUBLIC_RELEASES_TOKEN" in content
    assert "--mode check" in content
    assert "--mode ensure-release" in content
    assert '--github-output "$GITHUB_OUTPUT"' in content
    assert "PUBLIC_RELEASES_TOKEN: ${{ secrets.PUBLIC_RELEASES_TOKEN }}" in content
    assert "Smoke-test specify-runtime release binary" in content
    assert 'SOURCE_REVISION="$(git rev-parse HEAD)"' in content
    assert (
        "tools/specify-runtime/internal/buildinfo.SourceRevision=${SOURCE_REVISION}"
        in content
    )
    assert "tools/specify-runtime/internal/buildinfo.BuildDirty=false" in content
    assert (
        "tools/specify-runtime/internal/buildinfo.ReleaseIdentity=${identity_marker}"
        in content
    )
    assert (
        './dist/release-tools/specify-runtime-linux-amd64 --help | grep -q "cognition"'
        in content
    )
    assert (
        './dist/release-tools/specify-runtime-linux-amd64 --help | grep -q "artifact"'
        in content
    )
    assert (
        './dist/release-tools/specify-runtime-linux-amd64 --help | grep -q "workflow"'
        in content
    )
    assert (
        './dist/release-tools/specify-runtime-linux-amd64 --help | grep -q "validate"'
        in content
    )
    assert (
        'version_json="$(./dist/release-tools/specify-runtime-linux-amd64 version --format json)"'
        in content
    )
    assert ".data.cli_version == $version" in content
    assert ".data.source_revision == $revision" in content
    assert ".data.dirty == false" in content
    assert (
        "./dist/release-tools/specify-runtime-linux-amd64 artifact catalog --format json | grep -q '\"quick-status\"'"
        in content
    )
    assert (
        "./dist/release-tools/specify-runtime-linux-amd64 artifact catalog --format json | grep -q '\"plan-contract\"'"
        in content
    )
    assert "workflow --help 2>&1" in content
    assert (
        "show ensure enter next complete-stage transition reopen block reconcile-blocker resolve closeout"
        in content
    )
    assert "work --help 2>&1" in content
    assert 'grep -q -- "unblock"' in content
    assert "design --help 2>&1" in content
    assert 'grep -q -- "direction-confirm"' in content
    assert "api show design.preview-lint --format json" in content
    assert "api show design.prompt --format json" in content
    assert 'grep -q -- "--content"' in content
    assert "api show evidence.source-continuity-manifest --format json" in content
    assert 'grep -q -- "byte-stable"' in content
    assert 'grep -q -- "concept"' in content
    for capability in (
        '"api.ensure"',
        '"api.pack"',
        '"artifact.show-many"',
        '"artifact.patch-batch"',
        '"workflow.ensure"',
    ):
        assert capability in content
    assert 'cognition scan-prepare --help 2>&1 | grep -q -- "-force"' in content
    assert 'cognition scan-formats --help' in content
    assert (
        'cognition scan-policy-stage --help 2>&1 | grep -q -- "-proposal-json"'
        in content
    )
    assert (
        'cognition scan-policy-confirm --help 2>&1 | grep -q -- "-proposal-digest"'
        in content
    )
    assert (
        'cognition scan-lease --help 2>&1 | grep -q -- "-worker-capacity-tokens"'
        in content
    )
    assert 'cognition scan-accept --help 2>&1 | grep -q -- "-packet-id"' in content
    assert 'semantic_audit_resume_status":"fresh' in content
    assert 'semantic_audit_resume_status":"needs-rerun' in content
    assert "gh release create" not in content
    assert 'gh release upload "$VERSION" dist/release-tools/* --clobber' not in content
    assert "scripts/publish-runtime-release.py" in content
    assert "release_notes.md" not in content
    assert "scripts/release-note-commits.sh" not in content
    assert (
        'IDENTITY_MARKER="specify-runtime.release.v1,version=${VERSION},revision=${SOURCE_REVISION},dirty=false"'
        in content
    )
    assert 'grep -aF -- "$IDENTITY_MARKER" "$asset"' in content
    assert '--mode ensure-release' in content
    assert 'build_tool "project-cognition"' not in content
    assert 'build_tool "spec-lint"' not in content
    assert "## What's Changed" not in content


def test_project_handbook_runtime_regression_includes_install_suite():
    content = (ROOT / "PROJECT-HANDBOOK.md").read_text(encoding="utf-8")

    assert "tests/test_project_cognition_runtime_install.py" in content
    assert "tests/test_specify_runtime.py" in content


def test_runtime_fallback_release_smokes_namespaced_cognition_commands():
    content = (
        ROOT / ".github" / "workflows" / "release-specify-runtime.yml"
    ).read_text(encoding="utf-8")

    assert "actions/checkout@v7" in content
    assert "PUBLIC_RELEASES_REPO: chenziyang110/spec-kit-plus-releases" in content
    assert "contents: read" in content
    assert "persist-credentials: false" in content
    assert 'bin/specify-runtime-linux-amd64 --help | grep -q "cognition"' in content
    assert "ref: ${{ github.event.release.tag_name }}" in content
    assert "fetch-depth: 1" in content
    assert 'SOURCE_REVISION="$(git rev-parse HEAD)"' in content
    assert "scripts/publish-runtime-release.py" in content
    assert "--assets-dir tools/specify-runtime/bin" in content
    assert '--target-repo "${{ env.PUBLIC_RELEASES_REPO }}"' in content
    assert "--token-env PUBLIC_RELEASES_TOKEN" in content
    assert "--mode check" in content
    assert "--mode ensure-release" in content
    assert '--github-output "$GITHUB_OUTPUT"' in content
    assert 'PUBLIC_RELEASES_TOKEN: ${{ secrets.PUBLIC_RELEASES_TOKEN }}' in content
    assert (
        "tools/specify-runtime/internal/buildinfo.SourceRevision=${SOURCE_REVISION}"
        in content
    )
    assert "tools/specify-runtime/internal/buildinfo.BuildDirty=false" in content
    assert (
        "tools/specify-runtime/internal/buildinfo.ReleaseIdentity=${IDENTITY_MARKER}"
        in content
    )
    assert (
        'bin/specify-runtime-linux-amd64 cognition scan-prepare --help 2>&1 | grep -q -- "-force"'
        in content
    )
    assert 'bin/specify-runtime-linux-amd64 cognition scan-formats --help' in content
    assert (
        'bin/specify-runtime-linux-amd64 cognition scan-policy-stage --help 2>&1 | grep -q -- "-proposal-json"'
        in content
    )
    assert (
        'bin/specify-runtime-linux-amd64 cognition scan-policy-confirm --help 2>&1 | grep -q -- "-proposal-digest"'
        in content
    )
    assert (
        'bin/specify-runtime-linux-amd64 cognition scan-lease --help 2>&1 | grep -q -- "-worker-capacity-tokens"'
        in content
    )
    assert (
        'bin/specify-runtime-linux-amd64 cognition scan-accept --help 2>&1 | grep -q -- "-packet-id"'
        in content
    )
    assert (
        'version_json="$(bin/specify-runtime-linux-amd64 version --format json)"'
        in content
    )
    assert ".data.cli_version == $version" in content
    assert ".data.source_revision == $revision" in content
    assert ".data.dirty == false" in content
    assert ".data.source_revision == $revision and .data.dirty == false" in content
    assert (
        'IDENTITY_MARKER="specify-runtime.release.v1,version=${VERSION},revision=${SOURCE_REVISION},dirty=false"'
        in content
    )
    assert 'grep -aF -- "$IDENTITY_MARKER" "$asset"' in content
    assert 'grep -aF -- "specify-runtime.v1" "$asset"' in content
    assert (
        "bin/specify-runtime-linux-amd64 artifact catalog --format json | grep -q '\"quick-status\"'"
        in content
    )
    assert (
        "bin/specify-runtime-linux-amd64 artifact catalog --format json | grep -q '\"plan-contract\"'"
        in content
    )
    assert "workflow --help 2>&1" in content
    assert (
        "show ensure enter next complete-stage transition reopen block reconcile-blocker resolve closeout"
        in content
    )
    assert "work --help 2>&1" in content
    assert 'grep -q -- "unblock"' in content
    assert "design --help 2>&1" in content
    assert 'grep -q -- "direction-confirm"' in content
    assert "api show design.preview-lint --format json" in content
    assert "api show design.prompt --format json" in content
    assert 'grep -q -- "--content"' in content
    assert "api show evidence.source-continuity-manifest --format json" in content
    assert 'grep -q -- "byte-stable"' in content
    assert 'grep -q -- "concept"' in content


def test_release_workflows_accept_scan_formats_help_exit_code():
    workflows = (
        ROOT / ".github" / "workflows" / "release.yml",
        ROOT / ".github" / "workflows" / "release-specify-runtime.yml",
    )

    for workflow in workflows:
        content = workflow.read_text(encoding="utf-8")

        assert 'scan_formats_help="$(' in content
        assert "cognition scan-formats --help 2>&1 || true)" in content
        assert 'grep -q -- "-scan-set" <<<"$scan_formats_help"' in content
        assert "cognition scan-formats --help >/dev/null" not in content


def test_runtime_installers_require_artifact_and_workflow_capabilities() -> None:
    shell = (ROOT / "tools" / "specify-runtime" / "install.sh").read_text(
        encoding="utf-8"
    )
    powershell = (ROOT / "tools" / "specify-runtime" / "install.ps1").read_text(
        encoding="utf-8"
    )

    for capability in (
        "api.ensure",
        "api.pack",
        "artifact.checklist",
        "artifact.delete",
        "artifact.list",
        "artifact.patch",
        "artifact.patch-batch",
        "artifact.restore",
        "artifact.scaffold",
        "artifact.show-many",
        "artifact.submit",
        "cognition.archive-incompatible-store",
        "cognition.run",
        "cognition.scan-packet",
        "implement.task-reopen",
        "test-design.recover",
        "workflow.show",
        "workflow.ensure",
        "workflow.enter",
        "workflow.next",
        "workflow.complete-stage",
        "workflow.transition",
        "workflow.reopen",
        "workflow.block",
        "workflow.reconcile-blocker",
        "workflow.resolve",
        "workflow.closeout",
    ):
        assert capability in shell
        assert capability.replace(".", r"\.") in powershell

    assert "final-conclusion.v1" in shell
    assert "e2e.final-conclusion.v1" in powershell
    for filename in ("release.yml", "release-specify-runtime.yml"):
        content = (ROOT / ".github" / "workflows" / filename).read_text(encoding="utf-8")
        assert '"e2e.final-conclusion.v1"' in content

    assert "Downloaded binary version" in shell
    assert "Downloaded latest binary has no concrete release version" in shell
    assert "Downloaded binary reports inconsistent release provenance" in shell
    assert "Downloaded binary has invalid release provenance" in shell
    assert "Downloaded binary version" in powershell
    assert "Downloaded latest binary has no concrete release version" in powershell
    assert "Downloaded binary reports inconsistent release provenance" in powershell
    assert "Downloaded binary has invalid release provenance" in powershell


def test_release_trigger_uses_builtin_token_and_dispatches_release_once():
    content = (ROOT / ".github" / "workflows" / "release-trigger.yml").read_text(
        encoding="utf-8"
    )

    assert "actions: write" in content
    assert "token: ${{ secrets.GITHUB_TOKEN }}" in content
    assert "RELEASE_PAT" not in content
    assert "continue-on-error" not in content
    assert "pull-requests: write" not in content
    assert "gh pr create" not in content
    assert (
        'gh workflow run release.yml --ref main -f tag="${{ steps.version.outputs.tag }}"'
        in content
    )
    assert "-F backmerge=true" in content
    assert "Release workflow is building artifacts from the tag" in content
    assert "release completed" not in content.lower()
    assert "PR opened" not in content


def test_release_backmerge_only_after_publication():
    import yaml

    workflows = ROOT / ".github/workflows"
    publisher = yaml.safe_load((workflows / "release.yml").read_text(encoding="utf-8"))
    call = publisher["jobs"]["backmerge"]
    assert set(call["needs"]) == {"critical-regressions", "release"}
    assert "inputs.backmerge" in call["if"] and "always()" not in call["if"]
    assert call["uses"] == "./.github/workflows/release-backmerge.yml"
    assert call["with"]["tested_revision"] == "${{ needs.critical-regressions.outputs.source_revision }}"
    text = (workflows / "release-backmerge.yml").read_text(encoding="utf-8")
    jobs = yaml.safe_load(text)["jobs"]
    assert jobs["verify"]["permissions"] == {"contents": "read"}
    assert jobs["merge"]["needs"] == "verify"
    assert "PUBLIC_RELEASES_TOKEN" not in text
    assert ".prerelease == false" in text and ".draft == false" in text
    assert "actions/checkout" not in str(jobs["merge"])
    assert "--mode check" in text and "--mode ensure-release" not in text
    assert "complete == true" in text and "refs/heads/main" in text
    assert '.head.repo.full_name' in text and '.base.ref' in text
    assert 'sha="$HEAD_SHA"' in text and 'merge_method=merge' in text
    assert "--admin" not in text and "--approve" not in text


def test_runtime_attach_workflow_remains_fallback_only():
    content = (
        ROOT / ".github" / "workflows" / "release-specify-runtime.yml"
    ).read_text(encoding="utf-8")

    assert "release:" in content
    assert "types: [published]" in content
    assert "--assets-dir tools/specify-runtime/bin" in content
    assert "Check whether runtime assets are missing or invalid" in content
    assert "steps.assets.outputs.complete != 'true'" in content
    assert "scripts/publish-runtime-release.py" in content
    assert "gh release view" not in content
    assert "gh release download" not in content
    assert "gh release upload" not in content


def test_public_runtime_release_helper_is_covered() -> None:
    helper = (ROOT / "scripts" / "publish-runtime-release.py").read_text(
        encoding="utf-8"
    )
    tests = (ROOT / "tests" / "test_publish_runtime_release.py").read_text(
        encoding="utf-8"
    )

    assert '--token-env' in helper
    assert "validate_token_env" in helper
    assert "SHA256SUMS" in helper
    assert '"release",' in helper and '"upload",' in helper
    assert "ALLOWED_BINARY_ASSETS" in tests


def test_public_runtime_publishers_require_native_critical_regressions():
    import yaml

    workflows = ROOT / ".github" / "workflows"
    gate = yaml.safe_load((workflows / "release-critical-regressions.yml").read_text(encoding="utf-8"))
    smoke = gate["jobs"]["smoke"]
    assert set(smoke["strategy"]["matrix"]["os"]) == {
        "ubuntu-latest", "windows-latest", "macos-latest",
    }
    assert smoke["env"]["CGO_ENABLED"] == "0"
    steps = smoke["steps"]
    assert gate["jobs"]["resolve"]["steps"][0]["with"]["ref"] == "${{ inputs.source_ref }}"
    assert smoke["needs"] == "resolve"
    assert steps[0]["with"]["ref"] == "${{ needs.resolve.outputs.revision }}"
    setup = next(i for i, step in enumerate(steps) if "RUNNER_TEMP" in step.get("run", ""))
    native = next(i for i, step in enumerate(steps) if "go test" in step.get("run", ""))
    assert setup < native
    assert "resolve(strict=True)" in steps[setup]["run"]
    assert all(key in steps[setup]["run"] for key in ("TMPDIR", "TMP", "TEMP"))
    assert steps[native]["env"]["GIT_CONFIG_KEY_0"] == "maintenance.auto"
    assert steps[native]["env"]["GIT_CONFIG_VALUE_0"] == "false"
    commands = "\n".join(step.get("run", "") for step in steps)
    for contract in (
        "TestAdmissionDoesNotQueue", "TestProactive", "TestLegacyGreenfieldExactDebtReplay",
        "TestCloseoutBaselineRecoveryArgv", "TestLegacyCommittedGreenfieldWithoutNativeProof",
        "TestSourceEvidenceProjectRootAlias", "TestDoPrepareDeclaredFileArguments",
        "tests/codex_team/test_notify_hook_init.py",
        "test_real_init_installs_do_and_shared_playbook_schemas",
        "test_real_init_additive_profiles_preserve_do_edits_and_local_methods",
        "test_advanced_upgrade_prunes_only_unmodified_retired_spx_files",
        "test_native_do_finish_hook_rejects_unfinished_then_allows_completed_operation",
    ):
        assert contract in commands
    for filename, job, ref in (
        ("release.yml", "release", "${{ github.event_name == 'workflow_dispatch' && inputs.tag || github.ref }}"),
        ("release-specify-runtime.yml", "build-and-upload", "${{ github.event.release.tag_name }}"),
    ):
        flow = yaml.safe_load((workflows / filename).read_text(encoding="utf-8"))
        assert flow["jobs"]["critical-regressions"]["with"]["source_ref"] == ref
        assert flow["jobs"]["critical-regressions"]["uses"] == "./.github/workflows/release-critical-regressions.yml"
        assert flow["jobs"][job]["needs"] == "critical-regressions"
        assert any(
            step.get("env", {}).get("TESTED_REVISION") == "${{ needs.critical-regressions.outputs.source_revision }}"
            and step.get("run") == 'test "$(git rev-parse HEAD)" = "$TESTED_REVISION"'
            for step in flow["jobs"][job]["steps"]
        )

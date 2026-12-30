# Release Process

This document describes the automated release process for Spec Kit Plus.

## Overview

Run **Release Trigger** on `main` once. Three workflows handle the rest:

1. **Release Trigger Workflow** (`release-trigger.yml`) - Manages versioning and triggers release
2. **Release Workflow** (`release.yml`) - Builds and publishes public runtime artifacts
3. **Sync release branch** (`release-backmerge.yml`) - Verifies and merges the version PR after publication

This separation ensures that git tags always point to commits with the correct version in `pyproject.toml`.

## Before Creating a Release

**Important**: Write clear, descriptive commit messages!

### How CHANGELOG.md Works

If a root `CHANGELOG.md` exists, it is generated from your git commit messages.
Changes beyond the version field require manual review and are not auto-merged.

1. **During Development**: Write clear, descriptive commit messages:
   ```bash
   git commit -m "feat: Add new authentication feature"
   git commit -m "fix: Resolve timeout issue in API client (#123)"
   git commit -m "docs: Update installation instructions"
   ```

2. **When Releasing**: The release trigger workflow automatically:
   - Finds all commits since the last release tag
   - Formats them as changelog entries
   - Inserts them into CHANGELOG.md
   - Commits the updated changelog before creating the new tag

### Commit Message Best Practices

Good commit messages make good changelogs:
- **Be descriptive**: "Add user authentication" not "Update files"
- **Reference issues/PRs**: Include `(#123)` for automated linking
- **Use conventional commits** (optional): `feat:`, `fix:`, `docs:`, `chore:`
- **Keep it concise**: One line is ideal, details go in commit body

**Example commits that become good changelog entries:**
```
fix: prepend YAML frontmatter to Cursor .mdc files (#1699)
feat: add generic agent support with customizable command directories (#1639)
docs: document dual-catalog system for extensions (#1689)
```

## Creating a Release

### Option 1: Auto-Increment (Recommended for patches)

1. Go to **Actions** → **Release Trigger**
2. Click **Run workflow**
3. Leave the version field **empty**
4. Click **Run workflow**

The workflow will:
- Auto-increment the patch version (e.g., `0.1.10` → `0.1.11`)
- Update `pyproject.toml`
- Update `CHANGELOG.md` if present
- Commit changes to a `chore/release-vX.Y.Z` branch
- Create and push the git tag from that branch
- Commit the next development version and dispatch the release with automatic PR sync

### Option 2: Manual Version (For major/minor bumps)

1. Go to **Actions** → **Release Trigger**
2. Click **Run workflow**
3. Enter the desired version (e.g., `0.2.0` or `v0.2.0`)
4. Click **Run workflow**

The workflow will:
- Use your specified version
- Update `pyproject.toml`
- Update `CHANGELOG.md` if present
- Commit changes to a `chore/release-vX.Y.Z` branch
- Create and push the git tag from that branch
- Commit the next development version and dispatch the release with automatic PR sync

## What Happens Next

Once the release trigger workflow completes:

1. A `chore/release-vX.Y.Z` branch is pushed with the version bump commit
2. The git tag is pushed, pointing to that commit
3. The branch moves to the next patch's `.dev0` and **Create Release** is explicitly dispatched with `backmerge=true`. Only the built-in token pushes the tag to avoid a second publish run.
4. The tagged source passes a bounded critical contract suite on Linux, Windows and macOS (shared install/upgrade, native hook, JSON, Do, mutation admission and recovery). Both public publishers require this check before publishing missing or invalid assets. Full CI remains separate.
5. The unified runtime is cross-compiled for the five supported platforms
6. `scripts/publish-runtime-release.py` verifies provenance and publishes the five binaries plus `SHA256SUMS` to `chenziyang110/spec-kit-plus-releases`
7. After successful publication, **Sync release branch** checks the tested tag and both version-only commits, then opens or reuses the bot PR and merges it into `main` with a merge commit. This keeps the tag reachable from `main`.

## Workflow Details

### Release Trigger Workflow

**File**: `.github/workflows/release-trigger.yml`

**Trigger**: Manual (`workflow_dispatch`)

**Permissions Required**: `contents: write` and `actions: write` in the source repository.

**Steps**:
1. Checkout repository
2. Determine version (manual or auto-increment)
3. Check if tag already exists (prevents duplicates)
4. Create `chore/release-vX.Y.Z` branch
5. Update `pyproject.toml`
6. Update `CHANGELOG.md` from git commits if present
7. Commit changes
8. Push branch and tag
9. Push the development version and dispatch **Create Release** on `main`

### Release Workflow

**File**: `.github/workflows/release.yml`

**Trigger**: Explicit dispatch from **Release Trigger**, standalone dispatch or direct tag push (`v*`). Standalone runs do not request a backmerge by default.

**Permissions Required**: The publisher uses source `contents: read` and `PUBLIC_RELEASES_TOKEN` for the separate public releases repository. This secret is not passed to PR sync.

**Steps**:
1. Checkout repository at tag
2. Extract version from tag name
3. Check whether the matching public release and its exact asset set already exist
4. Cross-compile the unified `specify-runtime` binary for Linux amd64/arm64, macOS amd64/arm64, and Windows amd64
5. Verify embedded version, source revision, protocol, command/capability smoke checks, and SHA-256 checksums
6. Idempotently create or repair the public runtime release with exactly those five binaries and `SHA256SUMS`

### Sync release branch

In the source repository under **Settings → Actions → General → Workflow permissions**,
keep the read-only default and enable **Allow GitHub Actions to create and approve pull requests**.
Only the merge job requests `contents: write` and `pull-requests: write`. It does not
approve reviews, bypass branch rules or execute code from the release branch.
It requires the exact verified head SHA, the same repository, a bot-authored PR
and only the release and next-development version edits to `pyproject.toml`.

For a published release with a missing PR or a failed merge, run only the sync
workflow from the source repository (replace the example tag):

```bash
gh workflow run release-backmerge.yml --ref main -f tag=v0.8.21
```

Recovery rechecks the public artifacts and source revision without republishing.
If the release branch is already merged, it makes no change. If a branch has
unexpected commits, the version drifted, or repository rules prevent the merge,
review the difference or complete the required checks before retrying.

## Version Constraints

- Tags must follow format: `v{MAJOR}.{MINOR}.{PATCH}`
- Example valid versions: `v0.1.11`, `v0.2.0`, `v1.0.0`
- Auto-increment only bumps patch version
- Cannot create duplicate tags (workflow will fail)

## Benefits of This Approach

✅ **Version Consistency**: Git tags point to commits with matching `pyproject.toml` version

✅ **Single Source of Truth**: Version set once, used everywhere

✅ **Prevents Drift**: No more manual version synchronization needed

✅ **Clean Separation**: Versioning logic separate from artifact building

✅ **Flexibility**: Supports both auto-increment and manual versioning

## Troubleshooting

### No Commits Since Last Release

If you run the release trigger workflow when there are no new commits since the last tag:
- The workflow will still succeed
- The CHANGELOG will show "- Initial release" if it's the first release
- Or it will be empty if there are no commits
- Consider adding meaningful commits before releasing

**Best Practice**: Use descriptive commit messages - they become your changelog!

### Tag Already Exists

If you see "Error: Tag vX.Y.Z already exists!", you need to:
- Choose a different version number, or
- Delete the existing tag if it was created in error

### Release Workflow Didn't Trigger

Check that:
- The release trigger workflow completed successfully
- The tag was pushed (check repository tags)
- The release workflow is enabled in Actions settings

### Public Release Credential Missing

If the release workflow reports `Missing required publishing credential in PUBLIC_RELEASES_TOKEN`:
- create or rotate a fine-grained token that can create and edit releases in `chenziyang110/spec-kit-plus-releases`
- store it as the source repository Actions secret `PUBLIC_RELEASES_TOKEN`
- rerun the failed `Create Release` workflow for the same tag; publishing is idempotent and validates any existing assets before changing them
- verify the public release contains exactly five non-empty `specify-runtime-*` binaries plus `SHA256SUMS`

### Version Mismatch

The tag contains the released version. After sync, `main` should contain the
**next** patch with a `.dev0` suffix. Use **Sync release branch** above to
recover a missing merge; do not issue a second release just to update `main`.

## Legacy Behavior (Pre-v0.1.10)

Before this change, the release workflow:
- Created tags automatically on main branch pushes
- Updated `pyproject.toml` AFTER creating the tag
- Resulted in tags pointing to commits with outdated versions

This has been fixed in v0.1.10+.

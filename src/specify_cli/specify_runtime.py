"""Unified Specify runtime resolution, execution, installation, and binding."""

from __future__ import annotations

import hashlib
import importlib.metadata
import json
import math
import os
import platform
import re
import shutil
import stat
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any, Iterator, Sequence
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener, urlopen

from packaging.version import InvalidVersion, Version

from specify_cli.atomic_io import (
    atomic_write_text,
    interprocess_lock,
    read_local_state_text,
    safe_local_state_path,
)
from specify_cli.launcher import (
    resolve_runtime_launcher_argv,
    write_runtime_launcher_config,
)

# Runtime assets are public; Python CLI source remains in its separate repository.
REPO = "chenziyang110/spec-kit-plus-releases"
EXPECTED_RUNTIME_PROTOCOL = "specify-runtime.v1"
SOURCE_BUILD_MARKER_VERSION = 1
FALLBACK_RELEASE_MARKER_VERSION = 1
RUNTIME_LAUNCHER_BINDING_VERSION = 1
RUNTIME_DOWNLOAD_MIRRORS_ENV = "SPECIFY_RUNTIME_DOWNLOAD_MIRRORS"
RUNTIME_DOWNLOAD_TIMEOUT_ENV = "SPECIFY_RUNTIME_DOWNLOAD_TIMEOUT"
RUNTIME_TIMEOUT_ENV = "SPECIFY_RUNTIME_TIMEOUT_SECONDS"
DEFAULT_DOWNLOAD_TIMEOUT_SECONDS = 60
DEFAULT_RUNTIME_QUERY_TIMEOUT_SECONDS = 30
DEFAULT_RUNTIME_COMMAND_TIMEOUT_SECONDS = 300
RUNTIME_TIMEOUT_GRACE_SECONDS = 5
MAX_RUNTIME_TIMEOUT_SECONDS = 24 * 60 * 60
# Cold ``go build`` on Windows/CI can exceed two minutes after module fetch.
DEFAULT_SOURCE_BUILD_TIMEOUT_SECONDS = 300
# Public mirrors cannot access private releases. Keep them opt-in through
# SPECIFY_RUNTIME_DOWNLOAD_MIRRORS, which fully replaces this list.
# Template placeholders: {github_url} {repo} {version} {filename}
DEFAULT_DOWNLOAD_URL_TEMPLATES: tuple[str, ...] = (
    "{github_url}",
)
# Keep in sync with tools/specify-runtime/main.go defaultCapabilities().
# Install-time handshake requires every id here to be present on the binary.
REQUIRED_CAPABILITIES = (
    "do.start",
    "do.record",
    "do.validate",
    "do.finish",
    "do.resume",
    "do.scoped-recovery.v1",
    "do.show",
    "playbook.find",
    "playbook.show",
    "playbook.update",
    "playbook.validate",
    "do.prepare",
    "do.next",
    "do.complete",
    "playbook.metrics",
    "e2e.init",
    "e2e.status",
    "e2e.compact",
    "e2e.desktop-gui-evidence.v1",
    "e2e.final-conclusion.v1",
    "e2e.task-show",
    "e2e.scope-add",
    "e2e.task-start",
    "e2e.task-submit",
    "e2e.review-start",
    "e2e.review-submit",
    "e2e.task-accept",
    "e2e.reopen",
    "e2e.close",
    "api.handshake",
    "api.ensure",
    "api.list",
    "api.pack",
    "api.schema",
    "api.show",
    "artifact.catalog",
    "artifact.checklist",
    "artifact.delete",
    "artifact.list",
    "artifact.patch",
    "artifact.patch-batch",
    "artifact.prepare",
    "artifact.prune",
    "artifact.registry",
    "artifact.restore",
    "artifact.scaffold",
    "artifact.show",
    "artifact.show-many",
    "board.owner",
    "board.branch-policy",
    "board.feature-bootstrap",
    "board.reconcile",
    "board.show",
    "artifact.submit",
    "cognition.build-from-scan",
    "cognition.archive-incompatible-store",
    "cognition.changes",
    "cognition.claim-reconcile.apply",
    "cognition.claim-reconcile.prepare",
    "cognition.clear-dirty",
    "cognition.closeout",
    "cognition.closeout.apply",
    "cognition.closeout.inspect",
    "cognition.closeout.repair",
    "cognition.closeout.quarantine",
    "cognition.closeout-plan",
    "cognition.closeout.replay",
    "cognition.closeout.recovery.v1",
    "cognition.closeout.path-recovery.v1",
    "cognition.worker-delta.v1",
    "cognition.closeout.binding.v1",
    "cognition.closeout.binding.begin",
    "cognition.closeout.binding.seal",
    "cognition.closeout.binding.check",
    "cognition.scope-availability.v2",
    "cognition.scoped-register",
    "cognition.scoped-registration.v1",
    "cognition.compass",
    "cognition.complete-refresh",
    "cognition.confirm-ignore",
    "cognition.mutation-receipt",
    "cognition.delta.append",
    "cognition.delta.begin",
    "cognition.delta.status",
    "cognition.discover",
    "cognition.expand",
    "cognition.expansion.snapshot.v2",
    "cognition.claim-evidence.page.v1",
    "cognition.catalog.snapshot.v1",
    "cognition.generate-ignore",
    "cognition.identity-repair",
    "cognition.identity-repair.apply",
    "cognition.identity-repair.plan",
    "cognition.init-empty",
    "cognition.lexicon",
    "cognition.mark-dirty",
    "cognition.query",
    "cognition.read",
    "cognition.record-refresh",
    "cognition.run",
    "cognition.scan-accept",
    "cognition.scan-checkpoint",
    "cognition.scan-formats",
    "cognition.scan-lease",
    "cognition.scan-packet",
    "cognition.scan-policy-confirm",
    "cognition.scan-policy-stage",
    "cognition.scan-prepare",
    "cognition.scan-requeue",
    "cognition.scan-set",
    "cognition.scan-status",
    "cognition.scan-yield",
    "cognition.semantic-audit",
    "cognition.semantic-audit-resume",
    "cognition.semantic-intake",
    "cognition.status",
    "cognition.update",
    "cognition.validate-build",
    "cognition.validate-scan",
    "design.approve",
    "design.adopt",
    "design.adoption",
    "design.change",
    "design.direction-confirm",
    "design.diff",
    "design.impact",
    "design.export",
    "design.import",
    "design.iterate",
    "design.lint",
    "design.preview",
    "design.preview-manifest",
    "design.preview-lint",
    "design.prompt",
    "design.profiles",
    "design.register",
    "design.resolve",
    "design.ui-target",
    "design.ui-target-lint",
    "deep-research.audit-accept",
    "deep-research.audit-prepare",
    "deep-research.init",
    "deep-research.not-needed",
    "deep-research.publish",
    "deep-research.status",
    "deep-research.synthesize",
    "deep-research.track-accept",
    "deep-research.track-lease",
    "deep-research.track-prepare",
    "deep-research.track-reject",
    "deep-research.track-submit",
    "deep-research.track-yield",
    "deep-research.validate",
    "deep-research.verify-handoff",
    "test-design.audit-prepare",
    "test-design.handoff",
    "test-design.gap-reconcile",
    "test-design.init",
    "test-design.lane-accept",
    "test-design.lane-checkpoint",
    "test-design.lane-lease",
    "test-design.lane-prepare",
    "test-design.lane-yield",
    "test-design.projection-build",
    "test-design.projection-verify",
    "test-design.publish",
    "test-design.recover",
    "test-design.status",
    "test-design.synthesize",
    "test-design.universe-build",
    "test-design.validate",
    "discussion.archive",
    "discussion.bind-consumer",
    "discussion.checkpoint",
    "discussion.close",
    "discussion.confirm-handoff",
    "discussion.init",
    "discussion.import-material",
    "discussion.list",
    "discussion.mark-consumed",
    "discussion.mark-ready",
    "discussion.read-material",
    "discussion.resolve",
    "discussion.resume",
    "discussion.status",
    "discussion.validate-handoff",
    "discussion.write-handoff",
    "doctor.check",
    "evidence.allocate",
    "evidence.import",
    "evidence.register",
    "evidence.show",
    "evidence.smoothness-manifest",
    "evidence.smoothness-validate",
    "evidence.source-continuity-manifest",
    "evidence.source-continuity-adapter-catalog",
    "evidence.source-continuity-adapter-bridge",
    "evidence.source-continuity-adapter-probe",
    "evidence.source-continuity-adapter-plan",
    "evidence.source-continuity-adapter-execution",
    "evidence.source-continuity-validate",
    "evidence.visual-compare",
    "evidence.verify",
    "execution.announce",
    "execution.checkpoint",
    "execution.complete",
    "execution.control",
    "execution.guard",
    "execution.overview",
    "execution.show",
    "hook.extension-plan",
    "hook.validate-artifacts",
    "hook.validate-commit",
    "hook.validate-state",
    "implement.closeout",
    "implement.deferral-confirm",
    "implement.deferral-propose",
    "implement.packet-compile",
    "implement.result-merge",
    "implement.resume-audit",
    "implement.task-accept",
    "implement.task-next",
    "implement.task-reopen",
    "implement.task-start",
    "implement.validation-finish",
    "implement.validation-start",
    "implement.validation-status",
    "review.closeout",
    "review.exception-confirm",
    "review.exception-propose",
    "review.prepare",
    "review.resume-audit",
    "review.target-bind",
    "review.validate",
    "result.path",
    "result.submit",
    "accept.closeout",
    "accept.prepare",
    "accept.route-repair",
    "accept.validate",
    "sp-teams.auto-dispatch",
    "sp-teams.complete-batch",
    "sp-teams.doctor",
    "sp-teams.live-probe",
    "sp-teams.result-template",
    "sp-teams.status",
    "sp-teams.submit-result",
    "sp-teams.sync-back",
    "learning.applicability.v1",
    "learning.capture",
    "learning.capture-auto",
    "learning.list",
    "learning.metrics",
    "learning.promote",
    "learning.review",
    "learning.show",
    "learning.start",
    "learning.status",
    "prd-build.status",
    "prd-build.scaffold",
    "prd-scan.finalize",
    "prd-scan.init",
    "prd-scan.record-list",
    "prd-scan.record-remove",
    "prd-scan.record-show",
    "prd-scan.record-upsert",
    "prd-scan.status",
    "quick.archive",
    "quick.checkpoint-confirm",
    "quick.checkpoint-show",
    "quick.checkpoint-stage",
    "quick.allow-inline",
    "quick.close",
    "quick.cognition-closeout",
    "quick.item-accept",
    "quick.item-start",
    "quick.item-status",
    "quick.list",
    "quick.packet-compile",
    "quick.preflight",
    "quick.resume",
    "quick.status",
    "tasks.build",
    "tasks.finalize",
    "tasks.handoff",
    "tasks.remove",
    "tasks.set-root",
    "tasks.upsert",
    "validate.spec",
    "workflow.block",
    "workflow.closeout",
    "workflow.complete-stage",
    "workflow.enter",
    "workflow.ensure",
    "workflow.next",
    "workflow.reopen",
    "workflow.reconcile-blocker",
    "workflow.resolve",
    "workflow.show",
    "workflow.transition",
    "work.abandon",
    "work.begin",
    "work.block",
    "work.claim",
    "work.checkpoint",
    "work.finish",
    "work.interrupt",
    "work.resume",
    "work.scope-add",
    "work.show",
    "work.unblock",
)
# A pre-retirement binary is not compatible merely because its old surface is
# a superset: execution announce now accepts the packet-bound direct workflow.
_RETIRED_CAPABILITY_PREFIXES = ("run.", "candidate.")
_RETIRED_CAPABILITIES = frozenset(
    {
        "result.list",
        "result.show",
        "result.reopen",
        "result.depend",
        "accept.receipt",
        "cas.publish",
        "sync.safe",
    }
)
RUNTIME_COMMAND = "specify-runtime"
RUNTIME_ENV = "SPECIFY_RUNTIME_BIN"
RUNTIME_CACHE_ENV = "SPECIFY_RUNTIME_CACHE_DIR"
ALLOW_DIRTY_ENV = "SPECIFY_RUNTIME_ALLOW_DIRTY"
PROJECT_RUNTIME_RELATIVE_DIR = Path(".specify") / "bin"
PROJECT_RUNTIME_STATE_RELATIVE_DIR = Path(".specify") / "runtime"
RELEASE_VERSION_PATTERN = re.compile(
    r"^v[0-9]+(?:\.[0-9]+){2}(?:[-.][0-9A-Za-z.-]+)?$"
)
SOURCE_REVISION_PATTERN = re.compile(r"^[0-9a-fA-F]{40}(?:[0-9a-fA-F]{24})?$")


def default_runtime_version() -> str:
    """Pin stable packages to their matching release and let dev builds track latest."""

    try:
        package_version = Version(importlib.metadata.version("specify-cli"))
    except (importlib.metadata.PackageNotFoundError, InvalidVersion):
        return "latest"
    if package_version.is_devrelease or package_version.is_prerelease or package_version.local:
        return "latest"
    return f"v{package_version.public}"


DEFAULT_VERSION = default_runtime_version()


class SpecifyRuntimeError(RuntimeError):
    """Raised when the unified runtime cannot be resolved or invoked."""


class SpecifyRuntimeBindingError(SpecifyRuntimeError):
    """A project binding is unusable; automatic bootstrap must not bypass it."""

    def __init__(self) -> None:
        super().__init__(
            f"Project-pinned {RUNTIME_COMMAND} binding is unavailable or inconsistent. "
            "Preserve .specify/config.json and .specify/bin, then run integration "
            "repair through a trusted Spec Kit Plus launcher. Refusing "
            f"{RUNTIME_ENV}/PATH fallback and automatic installation for this project."
        )


class SpecifyRuntimeUnboundError(SpecifyRuntimeError):
    """A project was checked and has no runtime binding."""


def _is_short_runtime_query(args: Sequence[str]) -> bool:
    if not args or args[0] in {"version", "help", "--help", "-h", "api"}:
        return True
    if len(args) < 2:
        return False
    return args[1].strip().lower() in {
        "catalog",
        "checkpoint-show",
        "handshake",
        "item-status",
        "list",
        "registry",
        "resume",
        "schema",
        "show",
        "show-many",
        "status",
    }


def _runtime_command_timeout_seconds(args: Sequence[str]) -> float:
    raw = os.environ.get(RUNTIME_TIMEOUT_ENV, "").strip()
    if raw:
        try:
            budget = float(raw)
        except ValueError as exc:
            raise SpecifyRuntimeError(
                f"{RUNTIME_TIMEOUT_ENV} must be a positive number of seconds"
            ) from exc
        if not math.isfinite(budget) or budget <= 0 or budget > MAX_RUNTIME_TIMEOUT_SECONDS:
            raise SpecifyRuntimeError(
                f"{RUNTIME_TIMEOUT_ENV} must be a positive number of seconds "
                f"no greater than {MAX_RUNTIME_TIMEOUT_SECONDS}"
            )
    elif _is_short_runtime_query(args):
        budget = float(DEFAULT_RUNTIME_QUERY_TIMEOUT_SECONDS)
    else:
        budget = float(DEFAULT_RUNTIME_COMMAND_TIMEOUT_SECONDS)
    return budget + RUNTIME_TIMEOUT_GRACE_SECONDS


def _runtime_operation(args: Sequence[str]) -> str:
    operation = list(args[:2])
    while operation and operation[-1].startswith("-"):
        operation.pop()
    return " ".join(operation) or "command"


def get_platform() -> tuple[str, str]:
    system = platform.system().lower()
    if system == "darwin":
        goos = "darwin"
    elif system == "windows":
        goos = "windows"
    else:
        goos = "linux"

    if goos == "windows":
        return goos, "amd64"

    machine = platform.machine().lower()
    goarch = "arm64" if machine in ("arm64", "aarch64") else "amd64"
    return goos, goarch


def binary_filename() -> str:
    goos, goarch = get_platform()
    ext = ".exe" if goos == "windows" else ""
    return f"{RUNTIME_COMMAND}-{goos}-{goarch}{ext}"


def cache_dir() -> Path:
    override = os.environ.get(RUNTIME_CACHE_ENV, "").strip()
    if override:
        return Path(override).expanduser()
    return Path.home() / ".specify" / "bin"


def cached_executable() -> Path:
    name = f"{RUNTIME_COMMAND}.exe" if platform.system().lower() == "windows" else RUNTIME_COMMAND
    return cache_dir() / name


def runtime_executable_name() -> str:
    """Return the platform-native runtime executable filename."""

    return f"{RUNTIME_COMMAND}.exe" if platform.system().lower() == "windows" else RUNTIME_COMMAND


def project_runtime_relative_path() -> Path:
    """Return the stable project-relative runtime entrypoint path."""

    return PROJECT_RUNTIME_RELATIVE_DIR / runtime_executable_name()


def project_runtime_launcher_arg() -> str:
    """Return a shell-usable short runtime argv entry for generated guidance."""

    relative = project_runtime_relative_path()
    if platform.system().lower() == "windows":
        windows_relative = str(relative).replace("/", "\\")
        return f".\\{windows_relative}"
    return f"./{relative.as_posix()}"


def project_runtime_entrypoint_path(project_root: Path) -> Path:
    """Return the materialized runtime executable owned by one project."""

    root = Path(os.path.abspath(os.fspath(project_root.expanduser())))
    return safe_local_state_path(
        root / project_runtime_relative_path(),
        root=root,
    )


def content_addressed_runtime_path(digest: str) -> Path:
    """Return the immutable user-cache location for a runtime content digest."""

    normalized = digest.strip().lower()
    if len(normalized) != 64 or any(character not in "0123456789abcdef" for character in normalized):
        raise ValueError("runtime digest must be a lowercase SHA-256 value")
    return cache_dir() / "runtimes" / normalized / runtime_executable_name()


def _atomic_link_or_copy(
    source: Path, destination: Path, *, expected_sha256: str | None = None,
) -> None:
    """Publish an independent verified copy; the legacy name is compatibility only.

    Hardlinks make source, cache and project binaries mutually writable. Never
    create them here. Verify a private candidate before replacing a live pin;
    these observations do not provide hostile-writer isolation or a transaction
    across the cache, project pin and launcher configuration.
    """

    destination = safe_local_state_path(destination)
    before = source.lstat()
    if not stat.S_ISREG(before.st_mode):
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} source must be a regular non-link file")
    expected = expected_sha256 if expected_sha256 is not None else _sha256_file(source)
    if not isinstance(expected, str) or re.fullmatch(r"[0-9a-f]{64}", expected) is None:
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} copy requires a valid SHA-256")
    destination.parent.mkdir(parents=True, exist_ok=True)
    safe_local_state_path(destination)
    temporary: Path | None = None
    try:
        with source.open("rb") as reader:
            opened = os.fstat(reader.fileno())
            if not stat.S_ISREG(opened.st_mode) or not os.path.samestat(before, opened):
                raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} source changed before copying")
            # Keep the exclusive file open: do not unlink/reopen the candidate.
            with tempfile.NamedTemporaryFile(
                mode="wb", prefix=f".{destination.name}.", suffix=".candidate",
                dir=destination.parent, delete=False,
            ) as writer:
                temporary = Path(writer.name)
                shutil.copyfileobj(reader, writer, length=1024 * 1024)
                writer.flush()
                os.fsync(writer.fileno())
            after = os.fstat(reader.fileno())
            current = source.lstat()

            def version(info: os.stat_result) -> tuple[int, int, int, int]:
                return info.st_mode, info.st_size, info.st_mtime_ns, info.st_ctime_ns

            # Windows fstat/lstat can expose different ctime and mode values.
            # Keep each API's original snapshot; both must retain file identity.
            if not stat.S_ISREG(current.st_mode) or any(
                not os.path.samestat(initial, observed) or version(initial) != version(observed)
                for initial, observed in ((opened, after), (before, current))
            ):
                raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} source changed while copying")
        if _sha256_file(temporary) != expected:
            raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} candidate failed integrity check")
        if platform.system().lower() != "windows":
            # Permissions apply only to the independent copy, never the source.
            # Do not propagate setuid, setgid or sticky bits from an input file.
            os.chmod(temporary, (stat.S_IMODE(opened.st_mode) & 0o777) | 0o111)
        safe_local_state_path(destination)
        os.replace(temporary, destination)
        temporary = None
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def _runtime_copy_is_current(path: Path, digest: str) -> bool:
    """A digest match alone does not make a legacy shared inode independent."""

    try:
        metadata = path.lstat()
    except FileNotFoundError:
        return False
    return (
        stat.S_ISREG(metadata.st_mode)
        and metadata.st_nlink == 1
        and _sha256_file(path) == digest
    )


def _ensure_project_runtime_gitignore(project_root: Path) -> None:
    """Keep the materialized binary out of source control without hiding other helpers."""

    ignore_path = project_root / PROJECT_RUNTIME_RELATIVE_DIR / ".gitignore"
    ignored_names = (RUNTIME_COMMAND, f"{RUNTIME_COMMAND}.exe")
    try:
        existing = ignore_path.read_text(encoding="utf-8") if ignore_path.is_file() else ""
    except OSError:
        existing = ""
    lines = existing.splitlines()
    present = {line.strip() for line in lines}
    changed = False
    for name in ignored_names:
        if name not in present:
            lines.append(name)
            changed = True
    if changed or not ignore_path.exists():
        content = "\n".join(lines).strip() + "\n"
        atomic_write_text(ignore_path, content)


def _ensure_project_runtime_state_gitignore(project_root: Path) -> None:
    """Keep runtime-owned mutable state out of product source control."""

    root = Path(os.path.abspath(os.fspath(project_root.expanduser())))
    ignore_path = safe_local_state_path(
        root / PROJECT_RUNTIME_STATE_RELATIVE_DIR / ".gitignore",
        root=root,
    )
    ignore_path.parent.mkdir(parents=True, exist_ok=True)
    try:
        existing = ignore_path.read_text(encoding="utf-8") if ignore_path.is_file() else ""
    except OSError:
        existing = ""
    lines = existing.splitlines()
    present = {line.strip() for line in lines}
    changed = False
    for entry in ("*", "!.gitignore"):
        if entry not in present:
            lines.append(entry)
            changed = True
    if changed or not ignore_path.exists():
        atomic_write_text(ignore_path, "\n".join(lines).strip() + "\n")


def materialize_project_runtime_entrypoint(project_root: Path, binary: str | Path) -> Path:
    """Pin a compatible runtime into the user cache and one project-local short path."""

    requested_source = Path(binary).expanduser()
    if requested_source.is_symlink():
        raise SpecifyRuntimeError(
            f"{RUNTIME_COMMAND} source must not be a symbolic link: {requested_source}"
        )
    source = requested_source.resolve(strict=True)
    if not source.is_file():
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} source must be a regular file: {source}")

    # Check both destinations before writing either. Keep the existing path owner
    # for project pins and apply the same link/junction rejection to cache paths.
    project_binary = project_runtime_entrypoint_path(project_root)
    digest = _sha256_file(source)
    cached = safe_local_state_path(content_addressed_runtime_path(digest), root=cache_dir())
    if not _runtime_copy_is_current(cached, digest):
        _atomic_link_or_copy(source, cached, expected_sha256=digest)
    if not _runtime_copy_is_current(cached, digest):
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} cache materialization failed integrity check")

    if not _runtime_copy_is_current(project_binary, digest):
        _atomic_link_or_copy(cached, project_binary, expected_sha256=digest)
    if not _runtime_copy_is_current(project_binary, digest):
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} project entrypoint failed integrity check")
    if platform.system().lower() != "windows":
        os.chmod(project_binary, project_binary.stat().st_mode | 0o111)
    _ensure_project_runtime_gitignore(project_root)
    _ensure_project_runtime_state_gitignore(project_root)
    return project_binary


def github_download_url(version: str = DEFAULT_VERSION) -> str:
    """Return the canonical GitHub Releases download URL for this platform asset."""

    filename = binary_filename()
    if version == "latest":
        return f"https://github.com/{REPO}/releases/latest/download/{filename}"
    return f"https://github.com/{REPO}/releases/download/{version}/{filename}"


def download_url(version: str = DEFAULT_VERSION) -> str:
    """Return the primary download URL (GitHub Releases)."""

    return github_download_url(version)


def _download_timeout_seconds() -> float:
    raw = os.environ.get(RUNTIME_DOWNLOAD_TIMEOUT_ENV, "").strip()
    if not raw:
        return float(DEFAULT_DOWNLOAD_TIMEOUT_SECONDS)
    try:
        value = float(raw)
    except ValueError as exc:
        raise SpecifyRuntimeError(
            f"{RUNTIME_DOWNLOAD_TIMEOUT_ENV} must be a positive number of seconds"
        ) from exc
    if value <= 0:
        raise SpecifyRuntimeError(
            f"{RUNTIME_DOWNLOAD_TIMEOUT_ENV} must be a positive number of seconds"
        )
    return value


def _download_url_templates() -> list[str]:
    """Return official-only defaults or explicitly configured sources."""

    override = os.environ.get(RUNTIME_DOWNLOAD_MIRRORS_ENV, "").strip()
    if override:
        templates = [part.strip() for part in override.split(",") if part.strip()]
        if not templates:
            raise SpecifyRuntimeError(
                f"{RUNTIME_DOWNLOAD_MIRRORS_ENV} is set but empty after parsing"
            )
        return templates
    return list(DEFAULT_DOWNLOAD_URL_TEMPLATES)


def download_urls(version: str = DEFAULT_VERSION) -> list[str]:
    """Return ordered candidate download URLs for the current platform asset."""

    filename = binary_filename()
    github_url = github_download_url(version)
    urls: list[str] = []
    seen: set[str] = set()
    for template in _download_url_templates():
        try:
            url = template.format(
                github_url=github_url,
                repo=REPO,
                version=version,
                filename=filename,
            )
        except (KeyError, IndexError, ValueError) as exc:
            raise SpecifyRuntimeError(
                f"Invalid download URL template {template!r}: {exc}"
            ) from exc
        if url in seen:
            continue
        seen.add(url)
        urls.append(url)
    return urls


def _download_from_url(url: str, destination: Path, *, timeout: float) -> None:
    request = Request(
        url,
        headers={
            "User-Agent": f"specify-cli/{DEFAULT_VERSION} ({RUNTIME_COMMAND}-installer)",
            "Accept": "application/octet-stream,*/*",
        },
        method="GET",
    )
    with urlopen(request, timeout=timeout) as response:  # noqa: S310 - HTTPS mirrors for public release assets
        status = getattr(response, "status", None) or response.getcode()
        if status is not None and int(status) >= 400:
            raise SpecifyRuntimeError(f"HTTP {status} from {url}")
        destination.parent.mkdir(parents=True, exist_ok=True)
        with destination.open("wb") as handle:
            shutil.copyfileobj(response, handle)
    size = destination.stat().st_size if destination.is_file() else 0
    if size < 1024:
        raise SpecifyRuntimeError(
            f"Downloaded asset from {url} is too small ({size} bytes); treating as failed"
        )


def _download_with_github_cli(version: str, destination: Path) -> Path:
    """Download one release asset through ``gh`` without exposing credentials.

    Git-backed installs can read a private repository while anonymous release
    URLs still return 404. The GitHub CLI reuses its credential store (or its
    supported token environment) without putting a token in argv, logs, or
    third-party mirror requests.
    """

    github_cli = shutil.which("gh")
    if github_cli is None:
        raise SpecifyRuntimeError(
            "GitHub CLI is not available for authenticated download"
        )

    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.unlink(missing_ok=True)
    command = [github_cli, "release", "download"]
    if version != "latest":
        command.append(version)
    command.extend(
        [
            "--repo",
            REPO,
            "--pattern",
            binary_filename(),
            "--output",
            str(destination),
        ]
    )
    try:
        result = subprocess.run(
            command,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            check=False,
            timeout=_download_timeout_seconds(),
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        destination.unlink(missing_ok=True)
        raise SpecifyRuntimeError(
            "Authenticated GitHub CLI release download could not run"
        ) from exc
    if result.returncode != 0:
        destination.unlink(missing_ok=True)
        raise SpecifyRuntimeError(
            "Authenticated GitHub CLI release download failed "
            f"(exit {result.returncode}); check `gh auth status`"
        )
    size = destination.stat().st_size if destination.is_file() else 0
    if size < 1024:
        destination.unlink(missing_ok=True)
        raise SpecifyRuntimeError(
            f"Authenticated GitHub CLI asset is too small ({size} bytes)"
        )
    return destination


def _github_tokens() -> Iterator[str]:
    """Read existing credentials without prompts, persistence, or secret output."""

    seen: set[str] = set()
    for name in ("GH_TOKEN", "GITHUB_TOKEN"):
        token = os.environ.get(name, "").strip()
        if re.fullmatch(r"[!-~]{1,4096}", token) and token not in seen:
            seen.add(token)
            yield token

    git = shutil.which("git")
    if git is None:
        return
    environment = dict(os.environ)
    environment.update(
        GIT_TERMINAL_PROMPT="0", GCM_INTERACTIVE="never",
        GIT_ASKPASS="", SSH_ASKPASS="",
    )
    try:
        result = subprocess.run(
            [git, "-c", "credential.interactive=false", "-c", "core.askPass=", "credential", "fill"],
            input=f"protocol=https\nhost=github.com\npath={REPO}.git\n\n",
            env=environment, capture_output=True, text=True,
            encoding="utf-8", errors="replace", check=False,
            timeout=min(10.0, _download_timeout_seconds()),
        )
    except (OSError, subprocess.TimeoutExpired):
        return
    if result.returncode != 0:
        return
    fields = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
    token = fields.get("password", "")
    if re.fullmatch(r"[!-~]{1,4096}", token) and token not in seen:
        yield token


class _GitHubAssetRedirect(HTTPRedirectHandler):
    """Follow signed HTTPS asset redirects without forwarding API credentials."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        parsed = urlsplit(newurl)
        if parsed.scheme != "https" or not parsed.hostname or parsed.username or parsed.password:
            raise SpecifyRuntimeError("GitHub asset redirect is not a safe HTTPS URL")
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        if redirected is not None:
            redirected.remove_header("Authorization")
        return redirected


def _download_with_github_api(version: str, destination: Path) -> Path:
    """Use the same Git credential helper as source installs, without requiring gh.

    Tokens go only to fixed api.github.com URLs, never metadata-provided URLs or
    mirrors. GitHub may stream the asset or redirect to a signed HTTPS URL.
    Neither raw exception text nor signed redirect URLs belong in diagnostics.
    """

    base = f"https://api.github.com/repos/{REPO}/releases"
    selector = "latest" if version == "latest" else f"tags/{quote(version, safe='')}"
    opener = build_opener(_GitHubAssetRedirect())
    timeout = _download_timeout_seconds()
    error = (
        "No usable GitHub credentials; sign in with Git's credential helper or gh, "
        "or provide GH_TOKEN/GITHUB_TOKEN with repository Contents read access"
    )

    for token in _github_tokens():
        def request(url: str, accept: str) -> Request:
            req = Request(url, headers={
                "User-Agent": f"specify-cli/{DEFAULT_VERSION}",
                "Accept": accept,
                "X-GitHub-Api-Version": "2022-11-28",
            })
            req.add_unredirected_header("Authorization", f"Bearer {token}")
            return req

        try:
            with opener.open(request(f"{base}/{selector}", "application/vnd.github+json"), timeout=timeout) as response:
                raw = response.read(2 * 1024 * 1024 + 1)
            if len(raw) > 2 * 1024 * 1024:
                raise SpecifyRuntimeError("GitHub release metadata exceeds the size limit")
            metadata = json.loads(raw)
            assets = metadata.get("assets") if isinstance(metadata, dict) else None
            if not isinstance(assets, list):
                raise SpecifyRuntimeError("GitHub returned invalid release metadata")
            asset = next((a for a in assets if isinstance(a, dict) and a.get("name") == binary_filename()), None)
            if asset is None:
                raise SpecifyRuntimeError("The accessible GitHub release does not contain the required platform asset")
            asset_id, size = asset.get("id"), asset.get("size")
            if type(asset_id) is not int or asset_id <= 0 or type(size) is not int or size < 1024:
                raise SpecifyRuntimeError("GitHub returned invalid release asset metadata")
            digest = asset.get("digest")
            if digest is not None and (not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-fA-F]{64}", digest)):
                raise SpecifyRuntimeError("GitHub returned an invalid release asset digest")
            destination.parent.mkdir(parents=True, exist_ok=True)
            with opener.open(request(f"{base}/assets/{asset_id}", "application/octet-stream"), timeout=timeout) as response:
                with destination.open("wb") as handle:
                    shutil.copyfileobj(response, handle)
            if destination.stat().st_size != size:
                raise SpecifyRuntimeError("GitHub release asset size verification failed")
            if digest is not None and _sha256_file(destination) != digest[7:].lower():
                raise SpecifyRuntimeError("GitHub release asset SHA-256 verification failed")
            return destination
        except HTTPError as exc:
            error = f"GitHub API returned HTTP {exc.code}; verify release availability and repository Contents read access"
        except SpecifyRuntimeError as exc:
            error = str(exc)  # Only fixed, credential-free messages from this path.
        except (OSError, URLError, ValueError):
            error = "GitHub API download failed (network, TLS, local file, or invalid response)"
        destination.unlink(missing_ok=True)
    raise SpecifyRuntimeError(error) from None


def download(version: str = DEFAULT_VERSION, destination: Path | None = None) -> Path:
    """Download via official HTTP, authenticated gh/API, then opt-in mirrors."""

    cache = cache_dir()
    cache.mkdir(parents=True, exist_ok=True)
    dest = destination or cached_executable()
    urls = download_urls(version)
    timeout = _download_timeout_seconds()
    filename = binary_filename()
    print(
        f"  Downloading {RUNTIME_COMMAND} {version} asset {filename} "
        f"({len(urls)} source(s))...",
        file=sys.stderr,
    )
    errors: list[str] = []
    official_url = github_download_url(version)
    for index, url in enumerate(urls, start=1):
        label = "github" if url == official_url else "mirror"
        print(f"  [{index}/{len(urls)}] trying {label}: {url}", file=sys.stderr)
        try:
            _download_from_url(url, dest, timeout=timeout)
        except (OSError, URLError, TimeoutError, SpecifyRuntimeError) as exc:
            errors.append(f"{url}: {exc}")
            dest.unlink(missing_ok=True)
            if url == official_url:
                for method, downloader in (
                    ("GitHub CLI", _download_with_github_cli),
                    ("GitHub API (Git/environment credentials)", _download_with_github_api),
                ):
                    print(
                        f"  trying authenticated {method} fallback for {filename}...",
                        file=sys.stderr,
                    )
                    try:
                        downloader(version, dest)
                    except SpecifyRuntimeError as auth_exc:
                        errors.append(f"{method}: {auth_exc}")
                        dest.unlink(missing_ok=True)
                    else:
                        if platform.system().lower() != "windows":
                            os.chmod(dest, 0o755)
                        print(f"  Downloaded {RUNTIME_COMMAND} with authenticated {method}", file=sys.stderr)
                        return dest
            continue
        if platform.system().lower() != "windows":
            os.chmod(dest, 0o755)
        print(f"  Downloaded {RUNTIME_COMMAND} from {url}", file=sys.stderr)
        return dest
    detail = "; ".join(errors) if errors else "no download sources configured"
    raise SpecifyRuntimeError(
        f"Failed to download {RUNTIME_COMMAND} {version} asset {filename} "
        f"from all sources ({detail})"
    )


def _env_argv() -> list[str] | None:
    override = os.environ.get(RUNTIME_ENV, "").strip()
    if not override:
        return None
    return [override]


def _resolve_project_runtime_argv(project_root: Path) -> list[str] | None:
    """Resolve the nearest project without confusing broken pins with bootstrap.

    The nearest .specify entry is a boundary, even when it is incomplete. Reuse
    the existing launcher owner for digest/argv checks. No repair, lock, writes
    or subprocesses happen here. These reads are not an atomic check/use against
    concurrent or hostile changes to the config or executable.
    """

    from .launcher import (
        RUNTIME_LAUNCHER_BINDING_CONFIG_KEY,
        RUNTIME_LAUNCHER_CONFIG_KEY,
        SPECIFY_CONFIG_FILE,
        _load_config,
    )

    try:
        start = Path(os.path.abspath(os.fspath(project_root.expanduser())))
        selected: Path | None = None
        for candidate in (start, *start.parents):
            marker = candidate / ".specify"
            try:
                metadata = marker.lstat()
            except FileNotFoundError:
                continue
            safe_local_state_path(start, root=candidate)
            safe_local_state_path(marker, root=candidate)
            if not stat.S_ISDIR(metadata.st_mode):
                raise SpecifyRuntimeBindingError()
            selected = candidate
            break

        if selected is None:
            # Preserve the existing explicit resolver seam for bootstrap callers.
            launcher = resolve_runtime_launcher_argv(project_root)
            return list(launcher) if launcher else None

        config = safe_local_state_path(selected / SPECIFY_CONFIG_FILE, root=selected)
        try:
            config_metadata = config.lstat()
        except FileNotFoundError:
            pass
        else:
            if not stat.S_ISREG(config_metadata.st_mode):
                raise SpecifyRuntimeBindingError()
        launcher = resolve_runtime_launcher_argv(selected)
        if launcher:
            return list(launcher)

        # Reinspect after failed resolution rather than silently choosing a
        # different binary. Malformed state cannot prove absence of a binding.
        payload = _load_config(config)
        if payload is None or any(key in payload for key in (
            RUNTIME_LAUNCHER_CONFIG_KEY, RUNTIME_LAUNCHER_BINDING_CONFIG_KEY,
        )):
            raise SpecifyRuntimeBindingError()
        # An orphaned pin also indicates interrupted/deleted binding state,
        # including a pin left by a different native platform.
        for filename in (RUNTIME_COMMAND, f"{RUNTIME_COMMAND}.exe"):
            pin = safe_local_state_path(
                selected / PROJECT_RUNTIME_RELATIVE_DIR / filename, root=selected,
            )
            try:
                pin.lstat()
            except FileNotFoundError:
                continue
            raise SpecifyRuntimeBindingError()
        return None
    except (OSError, ValueError) as exc:
        raise SpecifyRuntimeBindingError() from exc


def resolve_specify_runtime_binary(project_root: Path | None = None) -> list[str]:
    """Prefer the nearest project pin; only unbound callers may use env/PATH."""

    if project_root is not None:
        launcher = _resolve_project_runtime_argv(project_root)
        if launcher:
            return launcher

    env_argv = _env_argv()
    if env_argv:
        return env_argv

    resolved = shutil.which(RUNTIME_COMMAND)
    if resolved:
        return [resolved]

    raise SpecifyRuntimeError(
        f"{RUNTIME_COMMAND} binary not found; configure runtime_launcher, set {RUNTIME_ENV}, "
        f"or install {RUNTIME_COMMAND} on PATH"
    )


def run_specify_runtime(
    args: list[str],
    *,
    cwd: Path,
    check: bool = True,
    install_if_missing: bool = False,
    project_runtime_only: bool = False,
) -> dict[str, Any]:
    """Run specify-runtime and parse its JSON object stdout.

    Project-only callers can distinguish an unbound project from a broken
    binding without hashing the pin twice or invoking a PATH/override binary.
    """

    if project_runtime_only:
        runtime_argv = _resolve_project_runtime_argv(cwd)
        if not runtime_argv:
            raise SpecifyRuntimeUnboundError(f"No project-pinned {RUNTIME_COMMAND} binding")
    else:
        try:
            runtime_argv = resolve_specify_runtime_binary(cwd)
        except SpecifyRuntimeBindingError:
            # An unusable configured pin is not permission to install or execute
            # another runtime, even when a caller enables bootstrap installation.
            raise
        except SpecifyRuntimeError:
            if not install_if_missing:
                raise
            runtime_argv = [str(ensure_binary())]
    command = [*runtime_argv, *args]
    timeout = _runtime_command_timeout_seconds(args)
    try:
        result = subprocess.run(
            command,
            cwd=cwd,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="strict",
            check=False,
            timeout=timeout,
        )
    except subprocess.TimeoutExpired as exc:
        raise SpecifyRuntimeError(
            f"{RUNTIME_COMMAND} {_runtime_operation(args)} timed out after "
            f"{timeout:g} seconds; inspect the runtime command's locks and child processes"
        ) from exc
    except UnicodeError as exc:
        raise SpecifyRuntimeError(
            f"{RUNTIME_COMMAND} {_runtime_operation(args)} returned invalid UTF-8"
        ) from exc
    output = (result.stdout or "").strip()
    if not output:
        if result.returncode != 0:
            detail = (result.stderr or f"{RUNTIME_COMMAND} failed").strip()
            raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} {' '.join(args)} failed: {detail}")
        return {}
    try:
        payload = _decode_runtime_response(output)
    except (ValueError, TypeError, RecursionError) as exc:
        raise SpecifyRuntimeError(
            f"{RUNTIME_COMMAND} {_runtime_operation(args)} returned invalid JSON"
        ) from exc
    if not isinstance(payload, dict):
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} {' '.join(args)} returned non-object JSON")
    if _is_runtime_envelope(payload):
        envelope_status = str(payload.get("status") or "").strip().lower()
        structured_block = (
            result.returncode == 10
            and envelope_status in {"blocked", "repairable-block"}
        )
        # A diagnostic block is an explicit protocol result, not a blanket
        # exemption for delivery errors, signals, or a contradictory exit 0.
        if (
            check
            and envelope_status in {"blocked", "repairable-block"}
            and not structured_block
        ):
            raise SpecifyRuntimeError(
                f"{RUNTIME_COMMAND} {_runtime_operation(args)} returned "
                f"{envelope_status} with unexpected exit code {result.returncode}"
            )
        if (
            check
            and result.returncode != 0
            and not structured_block
        ):
            detail = str(
                result.stderr
                or payload.get("summary")
                or output
                or f"{RUNTIME_COMMAND} failed"
            ).strip()
            raise SpecifyRuntimeError(
                f"{RUNTIME_COMMAND} {' '.join(args)} failed: {detail}"
            )
        if args[:1] == ["cognition"]:
            data = payload.get("data")
            if isinstance(data, dict):
                return data
        if structured_block:
            return payload
    if check and result.returncode != 0:
        detail = str(
            result.stderr
            or payload.get("summary")
            or output
            or f"{RUNTIME_COMMAND} failed"
        ).strip()
        raise SpecifyRuntimeError(f"{RUNTIME_COMMAND} {' '.join(args)} failed: {detail}")
    return payload


def _is_runtime_envelope(payload: dict[str, Any]) -> bool:
    return all(
        key in payload
        for key in (
            "status",
            "summary",
            "data",
            "items",
            "blockers",
            "show_argv",
            "next_argv",
        )
    )


def _decode_runtime_response(output: str) -> Any:
    """Read a single unambiguous JSON value from the runtime process.

    Keep existing Python number types (including exact integers). Reject
    duplicate decoded keys and non-finite floats instead of silently changing
    capability or result facts. This is parsing, not source authentication.
    """

    def unique_object(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
        result: dict[str, Any] = {}
        for key, value in pairs:
            if key in result:
                raise ValueError("duplicate runtime JSON key")
            result[key] = value
        return result

    def invalid_constant(value: str) -> None:
        raise ValueError("non-finite runtime JSON number")

    def finite_float(value: str) -> float:
        result = float(value)
        if not math.isfinite(result):
            raise ValueError("non-finite runtime JSON number")
        return result

    return json.loads(
        output, object_pairs_hook=unique_object,
        parse_constant=invalid_constant, parse_float=finite_float,
    )



def _runtime_handshake(
    argv: Sequence[str],
    *,
    cwd: Path | None = None,
) -> dict[str, object] | None:
    if not argv:
        return None
    try:
        result = subprocess.run(
            [*argv, "api", "handshake", "--format", "json"],
            cwd=cwd,
            capture_output=True,
            check=False,
            encoding="utf-8",
            errors="strict",
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.SubprocessError, UnicodeError):
        return None
    if result.returncode != 0:
        return None
    try:
        payload = _decode_runtime_response(result.stdout)
    except (ValueError, TypeError, RecursionError):
        return None
    if not isinstance(payload, dict):
        return None
    if "status" in payload:
        status = payload["status"]
        if not isinstance(status, str) or status.strip().lower() != "ok":
            return None
    if "data" in payload:
        data = payload["data"]
        return data if isinstance(data, dict) else None
    return payload


def launcher_supports_required_commands(
    argv: Sequence[str],
    *,
    cwd: Path | None = None,
) -> bool:
    """Require the current surface, including retirement of old Run commands."""

    return _runtime_supports_required_commands(_runtime_handshake(argv, cwd=cwd))


def _runtime_supports_required_commands(info: dict[str, object] | None) -> bool:
    """Validate one observed handshake without executing another subprocess."""

    if info is None:
        return False
    protocol = info.get("protocol_version") or info.get("runtime_protocol")
    capabilities = info.get("capability_ids") or info.get("capabilities")
    if protocol != EXPECTED_RUNTIME_PROTOCOL or not isinstance(capabilities, list):
        return False
    if not all(
        isinstance(capability, str) and capability and capability.strip() == capability
        for capability in capabilities
    ):
        return False
    capability_set = set(capabilities)
    if any(
        capability.startswith(_RETIRED_CAPABILITY_PREFIXES)
        or capability in _RETIRED_CAPABILITIES
        for capability in capability_set
    ):
        return False
    return all(capability in capability_set for capability in REQUIRED_CAPABILITIES)


def _runtime_identity_is_compatible(
    info: dict[str, object],
    *,
    allow_dirty: bool,
) -> bool:
    dirty = info.get("dirty")
    if not isinstance(dirty, bool):
        return False
    return allow_dirty or not dirty


def _release_identity_is_compatible(
    info: dict[str, object],
    *,
    expected_version: str,
) -> bool:
    cli_version = str(info.get("cli_version") or "").strip()
    source_revision = str(info.get("source_revision") or "").strip()
    if RELEASE_VERSION_PATTERN.fullmatch(cli_version) is None:
        return False
    if expected_version != "latest" and cli_version != expected_version:
        return False
    return (
        SOURCE_REVISION_PATTERN.fullmatch(source_revision) is not None
        and info.get("dirty") is False
    )


def _binary_is_compatible(binary: Path, *, allow_dirty: bool = False) -> bool:
    if not binary.is_file():
        return False
    info = _runtime_handshake((str(binary),))
    return (
        info is not None
        and _runtime_supports_required_commands(info)
        and _runtime_identity_is_compatible(info, allow_dirty=allow_dirty)
    )


def _release_binary_is_compatible(binary: Path, version: str) -> bool:
    if not binary.is_file():
        return False
    info = _runtime_handshake((str(binary),))
    return (
        info is not None
        and _runtime_supports_required_commands(info)
        and _release_identity_is_compatible(info, expected_version=version)
    )


def _clean_release_binary_meets_contract(binary: Path) -> bool:
    """Return whether a clean published release meets the current runtime contract.

    Unlike ``_release_binary_is_compatible``, this does not require the binary's
    ``cli_version`` to match the package pin. That lets installs continue when
    the package version has been bumped but the matching GitHub release asset is
    not published yet, as long as the latest clean release still exposes the
    required protocol and capabilities.
    """

    if not binary.is_file():
        return False
    info = _runtime_handshake((str(binary),))
    return (
        info is not None
        and _runtime_supports_required_commands(info)
        and _release_identity_is_compatible(info, expected_version="latest")
    )


def _allow_dirty_runtime() -> bool:
    return os.environ.get(ALLOW_DIRTY_ENV, "").strip().lower() in {
        "1",
        "true",
        "yes",
        "on",
    }


def _bundled_runtime_source() -> Path | None:
    module_dir = Path(__file__).resolve().parent
    candidates = [
        module_dir / "core_pack" / "tools" / RUNTIME_COMMAND,
        _local_runtime_source_checkout(),
    ]
    for candidate in candidates:
        if (
            candidate is not None
            and (candidate / "go.mod").is_file()
            and (candidate / "main.go").is_file()
        ):
            return candidate
    return None


def _local_runtime_source_checkout() -> Path | None:
    """Return the runtime source only when this module lives in a repo checkout."""

    candidate = Path(__file__).resolve().parent.parent.parent / "tools" / RUNTIME_COMMAND
    if (candidate / "go.mod").is_file() and (candidate / "main.go").is_file():
        return candidate
    return None


def _source_build_marker(binary: Path) -> Path:
    return binary.with_name(f"{binary.name}.source-build.json")


def _fallback_release_marker(binary: Path) -> Path:
    return binary.with_name(f"{binary.name}.fallback-release.json")


def _sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _source_fingerprint(source_dir: Path) -> str:
    source_files = sorted(
        (
            path
            for path in source_dir.rglob("*")
            if path.is_file() and (path.suffix == ".go" or path.name in {"go.mod", "go.sum"})
        ),
        key=lambda path: path.relative_to(source_dir).as_posix(),
    )
    digest = hashlib.sha256()
    for path in source_files:
        digest.update(path.relative_to(source_dir).as_posix().encode("utf-8"))
        digest.update(b"\0")
        with path.open("rb") as handle:
            for chunk in iter(lambda: handle.read(1024 * 1024), b""):
                digest.update(chunk)
        digest.update(b"\0")
    return digest.hexdigest()


def _runtime_contract_fingerprint() -> str:
    contract = {
        "runtime_protocol": EXPECTED_RUNTIME_PROTOCOL,
        "required_capabilities": list(REQUIRED_CAPABILITIES),
    }
    encoded = json.dumps(contract, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return hashlib.sha256(encoded).hexdigest()


def current_runtime_binding_metadata() -> dict[str, Any]:
    """Describe launcher binding and whether a source build may be used as fallback.

    ``source_build_required`` means a source-aligned build is *available as a
    fallback* when the release asset is missing or lacks required capabilities.
    It does **not** mean release download is skipped: ``ensure_binary`` always
    prefers a compatible prebuilt release first.
    """

    from specify_cli.launcher import resolve_specify_launcher_spec

    launcher = resolve_specify_launcher_spec()
    source_dir = _bundled_runtime_source()
    local_source_dir = _local_runtime_source_checkout()
    metadata: dict[str, Any] = {
        "binding_version": RUNTIME_LAUNCHER_BINDING_VERSION,
        "runtime_contract_sha256": _runtime_contract_fingerprint(),
        "specify_launcher_kind": launcher.kind,
        "source_build_required": False,
    }
    if launcher.kind == "source_bound":
        metadata["specify_launcher_argv"] = list(launcher.argv)
        if source_dir is not None:
            metadata["runtime_source_sha256"] = _source_fingerprint(source_dir)
            metadata["source_build_required"] = True
    elif launcher.kind == "local_environment" and local_source_dir is not None:
        metadata["runtime_source_sha256"] = _source_fingerprint(local_source_dir)
        metadata["source_build_required"] = True
    return metadata


def runtime_binding_metadata_matches(
    persisted: object,
    current: dict[str, Any] | None = None,
) -> bool:
    """Return whether a persisted runtime binding still matches the current source."""

    current = current or current_runtime_binding_metadata()
    if not bool(current.get("source_build_required")):
        return True
    if not isinstance(persisted, dict):
        return False
    return (
        persisted.get("binding_version") == current.get("binding_version")
        and persisted.get("runtime_contract_sha256")
        == current.get("runtime_contract_sha256")
        and persisted.get("runtime_source_sha256")
        == current.get("runtime_source_sha256")
        and persisted.get("specify_launcher_kind")
        == current.get("specify_launcher_kind")
        and persisted.get("specify_launcher_argv")
        == current.get("specify_launcher_argv")
        and bool(persisted.get("source_build_required"))
        == bool(current.get("source_build_required"))
    )


def _write_source_build_marker(binary: Path, source_dir: Path) -> None:
    marker = {
        "marker_version": SOURCE_BUILD_MARKER_VERSION,
        "binary_sha256": _sha256_file(binary),
        "runtime_contract_sha256": _runtime_contract_fingerprint(),
        "source_sha256": _source_fingerprint(source_dir),
    }
    atomic_write_text(
        _source_build_marker(binary),
        json.dumps(marker, sort_keys=True, separators=(",", ":")) + "\n",
    )
    _fallback_release_marker(binary).unlink(missing_ok=True)


def _write_fallback_release_marker(binary: Path, requested_version: str) -> None:
    marker = {
        "marker_version": FALLBACK_RELEASE_MARKER_VERSION,
        "binary_sha256": _sha256_file(binary),
        "runtime_contract_sha256": _runtime_contract_fingerprint(),
        "requested_version": requested_version,
    }
    atomic_write_text(
        _fallback_release_marker(binary),
        json.dumps(marker, sort_keys=True, separators=(",", ":")) + "\n",
    )
    _source_build_marker(binary).unlink(missing_ok=True)


def _source_build_marker_matches(binary: Path) -> bool:
    marker_path = _source_build_marker(binary)
    source_dir = _bundled_runtime_source()
    if source_dir is None or not marker_path.is_file() or not binary.is_file():
        return False
    try:
        marker = json.loads(read_local_state_text(marker_path, root=marker_path.parent))
        if not isinstance(marker, dict):
            return False
        return (
            marker.get("marker_version") == SOURCE_BUILD_MARKER_VERSION
            and marker.get("binary_sha256") == _sha256_file(binary)
            and marker.get("runtime_contract_sha256") == _runtime_contract_fingerprint()
            and marker.get("source_sha256") == _source_fingerprint(source_dir)
        )
    except (OSError, ValueError, json.JSONDecodeError):
        return False


def _fallback_release_marker_matches(binary: Path, requested_version: str) -> bool:
    marker_path = _fallback_release_marker(binary)
    if not marker_path.is_file() or not binary.is_file():
        return False
    try:
        marker = json.loads(read_local_state_text(marker_path, root=marker_path.parent))
        if not isinstance(marker, dict):
            return False
        return (
            marker.get("marker_version") == FALLBACK_RELEASE_MARKER_VERSION
            and marker.get("binary_sha256") == _sha256_file(binary)
            and marker.get("runtime_contract_sha256") == _runtime_contract_fingerprint()
            and marker.get("requested_version") == requested_version
        )
    except (OSError, ValueError, json.JSONDecodeError):
        return False


def _cached_binary_is_compatible(binary: Path, version: str = DEFAULT_VERSION) -> bool:
    # Prefer reusing either a matching source-built binary or a compatible
    # release binary. Source-bound installs no longer reject release caches.
    if _source_build_marker_matches(binary) and _binary_is_compatible(
        binary,
        allow_dirty=True,
    ):
        return True
    if _release_binary_is_compatible(binary, version):
        return True
    # Keep a clean latest-release fallback while the package pin has no asset yet.
    return _fallback_release_marker_matches(
        binary, version
    ) and _clean_release_binary_meets_contract(binary)


def _build_from_source(source_dir: Path, dest: Path) -> Path:
    if shutil.which("go") is None:
        raise SpecifyRuntimeError(
            f"{RUNTIME_COMMAND} source build requires Go on PATH "
            f"(used only after release download is unavailable or incompatible)"
        )

    cache_dir().mkdir(parents=True, exist_ok=True)
    dest.unlink(missing_ok=True)
    result = subprocess.run(
        ["go", "build", "-o", str(dest), "."],
        cwd=source_dir,
        # Match released runtime binaries: sqlite and the runtime are pure
        # Go, so native C toolchains must not alter the fallback artifact.
        env={**os.environ, "CGO_ENABLED": "0"},
        capture_output=True,
        check=False,
        encoding="utf-8",
        errors="replace",
        text=True,
        timeout=DEFAULT_SOURCE_BUILD_TIMEOUT_SECONDS,
    )
    if result.returncode != 0:
        detail = (result.stderr or result.stdout).strip()
        message = f"{RUNTIME_COMMAND} source build failed"
        if detail:
            message = f"{message}: {detail}"
        raise SpecifyRuntimeError(message)
    if platform.system().lower() != "windows":
        os.chmod(dest, 0o755)
    return dest


def _build_supported_binary_from_source(binary: Path, version: str, reason: str) -> Path:
    source_dir = _bundled_runtime_source()
    if source_dir is not None:
        print(
            f"  Building {RUNTIME_COMMAND} from bundled source because {reason}...",
            file=sys.stderr,
        )
        built = _build_from_source(source_dir, binary)
        if _binary_is_compatible(built, allow_dirty=True):
            _write_source_build_marker(built, source_dir)
            return built

    required = ", ".join(REQUIRED_CAPABILITIES)
    raise SpecifyRuntimeError(
        f"{RUNTIME_COMMAND} is incompatible. Required protocol "
        f"{EXPECTED_RUNTIME_PROTOCOL} and capabilities: {required}. Tried release asset "
        f"{version}; install a newer {RUNTIME_COMMAND} binary or set {RUNTIME_ENV}."
    )


def _ensure_supported_binary(binary: Path, version: str) -> Path:
    if _release_binary_is_compatible(binary, version):
        _fallback_release_marker(binary).unlink(missing_ok=True)
        return binary
    # A successful source build already wrote its marker and passed the dirty
    # contract check. Do not rebuild with a misleading "release lacks …" reason.
    if _source_build_marker_matches(binary) and _binary_is_compatible(
        binary,
        allow_dirty=True,
    ):
        return binary
    # Accept a clean published release that still meets protocol/capabilities
    # when the exact package pin is unpublished or lags the binary identity.
    if _clean_release_binary_meets_contract(binary):
        if version != "latest":
            _write_fallback_release_marker(binary, version)
            print(
                f"  Using clean release asset that meets the runtime contract "
                f"(package pin {version} has no matching identity on the binary)...",
                file=sys.stderr,
            )
        return binary
    return _build_supported_binary_from_source(
        binary,
        version,
        "release asset lacks the required runtime protocol, capabilities, or release identity",
    )


def _download_or_build_runtime(version: str, candidate: Path) -> Path:
    """Download the pinned release, then latest, then source-build as last resort."""

    try:
        return download(version, candidate)
    except Exception as pinned_exc:
        if version != "latest":
            try:
                print(
                    f"  Pinned release {version} unavailable "
                    f"({pinned_exc}); trying latest release asset...",
                    file=sys.stderr,
                )
                return download("latest", candidate)
            except Exception as latest_exc:
                return _build_supported_binary_from_source(
                    candidate,
                    version,
                    "pinned and latest release asset download failed "
                    f"(pinned={pinned_exc}; latest={latest_exc})",
                )
        return _build_supported_binary_from_source(
            candidate,
            version,
            f"release asset download failed ({pinned_exc})",
        )


def ensure_binary(version: str = DEFAULT_VERSION, force: bool = False) -> Path:
    """Return a cached specify-runtime binary, preferring release assets.

    Order:
    1. ``SPECIFY_RUNTIME_BIN`` when set and compatible
    2. Compatible cache hit (exact release, prior source build, or accepted
       clean-release fallback for the same package pin)
    3. Download the prebuilt GitHub release asset for the package pin
    4. If the pin has no asset, try the latest published release asset
    5. Fall back to bundled-source ``go build`` only if downloads fail or the
       binary lacks required protocol/capabilities

    Source-bound / local-checkout installs (``source_build_required``) still
    enable the source-build fallback; they no longer skip release download.
    """

    env_argv = _env_argv()
    if env_argv:
        binary = Path(env_argv[0]).expanduser()
        if _binary_is_compatible(binary, allow_dirty=_allow_dirty_runtime()):
            return binary
        raise SpecifyRuntimeError(
            f"{RUNTIME_ENV} points to an incompatible {RUNTIME_COMMAND} runtime. "
            f"Dirty development builds require {ALLOW_DIRTY_ENV}=1."
        )

    cache = cache_dir()
    cache.mkdir(parents=True, exist_ok=True)
    dest = cached_executable()
    if dest.exists() and not force and _cached_binary_is_compatible(dest, version):
        return dest

    with interprocess_lock(cache / f".{RUNTIME_COMMAND}.install.lock"):
        dest = cached_executable()
        if dest.exists() and not force and _cached_binary_is_compatible(dest, version):
            return dest

        candidate_fd, candidate_name = tempfile.mkstemp(
            prefix=f".{dest.name}.", suffix=".candidate", dir=cache
        )
        os.close(candidate_fd)
        candidate = Path(candidate_name)
        candidate_marker = _source_build_marker(candidate)
        candidate_fallback = _fallback_release_marker(candidate)
        dest_marker = _source_build_marker(dest)
        dest_fallback = _fallback_release_marker(dest)
        try:
            binary = _download_or_build_runtime(version, candidate)
            binary = _ensure_supported_binary(binary, version)
            os.replace(binary, dest)
            if candidate_marker.is_file():
                os.replace(candidate_marker, dest_marker)
            else:
                dest_marker.unlink(missing_ok=True)
            if candidate_fallback.is_file():
                os.replace(candidate_fallback, dest_fallback)
            else:
                dest_fallback.unlink(missing_ok=True)
            if platform.system().lower() != "windows":
                os.chmod(dest, 0o755)
            return dest
        finally:
            candidate.unlink(missing_ok=True)
            candidate_marker.unlink(missing_ok=True)
            candidate_fallback.unlink(missing_ok=True)


def write_project_launcher_config(project_root: Path, binary: Path) -> Path | None:
    """Materialize and persist the project-local runtime entrypoint."""

    return write_runtime_launcher_config(project_root, binary)

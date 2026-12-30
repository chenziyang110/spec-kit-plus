param(
    [string]$Version = $env:SPECIFY_RUNTIME_VERSION,
    [string]$Repo = $env:SPECIFY_RUNTIME_REPO,
    [string]$InstallDir = $env:SPECIFY_RUNTIME_INSTALL_DIR
)

$ErrorActionPreference = "Stop"
if ([string]::IsNullOrWhiteSpace($Version)) { $Version = "latest" }
if ([string]::IsNullOrWhiteSpace($Repo)) { $Repo = "chenziyang110/spec-kit-plus-releases" }
if (($Version -ne "latest") -and ($Version -notmatch '^v[0-9]+(\.[0-9]+){2}([.-][0-9A-Za-z.-]+)?$')) {
    throw "SPECIFY_RUNTIME_VERSION must be latest or a concrete release tag such as v0.6.6"
}
if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\specify-runtime"
}
if (-not [Environment]::Is64BitOperatingSystem) {
    throw "Only windows/amd64 release assets are published"
}

$binary = "specify-runtime"
$asset = "${binary}-windows-amd64.exe"
$githubUrl = if ($Version -eq "latest") {
    "https://github.com/${Repo}/releases/latest/download/${asset}"
} else {
    "https://github.com/${Repo}/releases/download/${Version}/${asset}"
}

# Official public release assets by default; custom mirrors are opt-in.
$templates = if (-not [string]::IsNullOrWhiteSpace($env:SPECIFY_RUNTIME_DOWNLOAD_MIRRORS)) {
    $env:SPECIFY_RUNTIME_DOWNLOAD_MIRRORS -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ }
} else {
    @(
        "{github_url}"
    )
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
$target = Join-Path $InstallDir "${binary}.exe"
$candidate = Join-Path $InstallDir ".${binary}.$PID.candidate.exe"

try {
    $ProgressPreference = "SilentlyContinue"
    $downloaded = $false
    $errors = New-Object System.Collections.Generic.List[string]
    foreach ($template in $templates) {
        $url = $template.
            Replace("{github_url}", $githubUrl).
            Replace("{repo}", $Repo).
            Replace("{version}", $Version).
            Replace("{filename}", $asset)
        Write-Host "    trying $url"
        try {
            Invoke-WebRequest -Uri $url -OutFile $candidate
            if ((Test-Path $candidate) -and ((Get-Item $candidate).Length -ge 1024)) {
                $downloaded = $true
                break
            }
            $errors.Add("${url}: empty or too-small response") | Out-Null
        } catch {
            $errors.Add("${url}: $($_.Exception.Message)") | Out-Null
            if (Test-Path $candidate) { Remove-Item -Force $candidate -ErrorAction SilentlyContinue }
        }
    }
    if (-not $downloaded) {
        throw "Failed to download ${asset} from all configured sources: $($errors -join '; ')"
    }

    $handshake = (& $candidate api handshake --format json 2>&1 | Out-String)
    if (($LASTEXITCODE -ne 0) -or
        ($handshake -notmatch '"protocol_version":"specify-runtime\.v1"') -or
        ($handshake -notmatch '"api\.ensure"') -or
        ($handshake -notmatch '"api\.pack"') -or
        ($handshake -notmatch '"discussion\.import-material"') -or
        ($handshake -notmatch '"discussion\.read-material"') -or
        ($handshake -notmatch '"artifact\.catalog"') -or
        ($handshake -notmatch '"artifact\.checklist"') -or
        ($handshake -notmatch '"artifact\.delete"') -or
        ($handshake -notmatch '"artifact\.list"') -or
        ($handshake -notmatch '"artifact\.patch"') -or
        ($handshake -notmatch '"artifact\.patch-batch"') -or
        ($handshake -notmatch '"artifact\.prepare"') -or
        ($handshake -notmatch '"artifact\.restore"') -or
        ($handshake -notmatch '"artifact\.scaffold"') -or
        ($handshake -notmatch '"artifact\.show"') -or
        ($handshake -notmatch '"artifact\.show-many"') -or
        ($handshake -notmatch '"artifact\.submit"') -or
        ($handshake -notmatch '"cognition\.archive-incompatible-store"') -or
        ($handshake -notmatch '"cognition\.closeout\.inspect"') -or
        ($handshake -notmatch '"cognition\.closeout\.repair"') -or
        ($handshake -notmatch '"cognition\.run"') -or
        ($handshake -notmatch '"cognition\.scan-packet"') -or
        ($handshake -notmatch '"implement\.task-reopen"') -or
        ($handshake -notmatch '"test-design\.recover"') -or
        ($handshake -notmatch '"e2e\.init"') -or
        ($handshake -notmatch '"e2e\.status"') -or
        ($handshake -notmatch '"e2e\.compact"') -or
        ($handshake -notmatch '"e2e\.task-show"') -or
        ($handshake -notmatch '"e2e\.scope-add"') -or
        ($handshake -notmatch '"e2e\.task-start"') -or
        ($handshake -notmatch '"e2e\.task-submit"') -or
        ($handshake -notmatch '"e2e\.review-start"') -or
        ($handshake -notmatch '"e2e\.review-submit"') -or
        ($handshake -notmatch '"e2e\.task-accept"') -or
        ($handshake -notmatch '"e2e\.reopen"') -or
        ($handshake -notmatch '"e2e\.close"') -or
        ($handshake -notmatch '"validate\.spec"') -or
        ($handshake -notmatch '"workflow\.show"') -or
        ($handshake -notmatch '"workflow\.ensure"') -or
        ($handshake -notmatch '"workflow\.enter"') -or
        ($handshake -notmatch '"workflow\.next"') -or
        ($handshake -notmatch '"workflow\.complete-stage"') -or
        ($handshake -notmatch '"workflow\.transition"') -or
        ($handshake -notmatch '"workflow\.reopen"') -or
        ($handshake -notmatch '"workflow\.block"') -or
        ($handshake -notmatch '"workflow\.reconcile-blocker"') -or
        ($handshake -notmatch '"workflow\.resolve"') -or
        ($handshake -notmatch '"workflow\.closeout"')) {
        throw "Downloaded binary failed the specify-runtime API handshake"
    }

    foreach ($capability in @("do.start", "do.record", "do.validate", "do.finish", "do.resume", "do.show", "playbook.find", "playbook.show", "playbook.update", "playbook.validate", "do.prepare", "do.next", "do.complete", "playbook.metrics", "do.scoped-recovery.v1")) {
        if ($handshake -notmatch ('"' + [regex]::Escape($capability) + '"')) {
            throw "Downloaded binary lacks required project operation capability: ${capability}"
        }
    }
    try {
        $handshakePayload = $handshake | ConvertFrom-Json
    } catch {
        throw "Downloaded binary returned an invalid specify-runtime API handshake"
    }
    foreach ($capability in @("cognition.expansion.snapshot.v2", "cognition.claim-evidence.page.v1", "cognition.catalog.snapshot.v1")) {
        if ($handshakePayload.data.capability_ids -notcontains $capability) {
            throw "Downloaded binary lacks required cognition snapshot capability: ${capability}"
        }
    }
    if ($handshakePayload.data.capability_ids -notcontains "cognition.closeout.recovery.v1") {
        throw "Downloaded binary lacks required cognition closeout recovery capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "e2e.desktop-gui-evidence.v1") {
        throw "Downloaded binary lacks required desktop GUI E2E evidence capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "e2e.final-conclusion.v1") {
        throw "Downloaded binary lacks required E2E final conclusion capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "cognition.closeout.path-recovery.v1") {
        throw "Downloaded binary lacks required cognition closeout path recovery capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "cognition.closeout.quarantine") {
        throw "Downloaded binary lacks required cognition closeout quarantine capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "cognition.worker-delta.v1") {
        throw "Downloaded binary lacks required worker cognition delta capability"
    }
    if ($handshakePayload.data.capability_ids -notcontains "cognition.closeout.binding.v1") {
        throw "Downloaded binary lacks required cognition closeout binding capability"
    }
    foreach ($capability in @("cognition.scope-availability.v2", "learning.applicability.v1", "cognition.closeout.binding.begin", "cognition.closeout.binding.seal", "cognition.closeout.binding.check")) {
        if ($handshakePayload.data.capability_ids -notcontains $capability) {
            throw "Downloaded binary lacks required scoped cognition or Learning applicability capability: ${capability}"
        }
    }
    foreach ($capability in @("cognition.scoped-register", "cognition.scoped-registration.v1")) {
        if ($handshakePayload.data.capability_ids -notcontains $capability) {
            throw "Downloaded binary lacks required scoped cognition registration capability: ${capability}"
        }
    }
    $versionText = (& $candidate version --format json 2>&1 | Out-String)
    if ($LASTEXITCODE -ne 0) {
        throw "Downloaded binary failed to report its release identity"
    }
    try {
        $versionPayload = $versionText | ConvertFrom-Json
    } catch {
        throw "Downloaded binary returned invalid version metadata"
    }
    $actualVersion = [string]$versionPayload.data.cli_version
    $sourceRevision = [string]$versionPayload.data.source_revision
    $dirty = $versionPayload.data.dirty
    $handshakeVersion = [string]$handshakePayload.data.cli_version
    $handshakeSourceRevision = [string]$handshakePayload.data.source_revision
    $handshakeDirty = $handshakePayload.data.dirty
    if ($Version -eq "latest") {
        if ($actualVersion -notmatch '^v[0-9]+(\.[0-9]+){2}([.-][0-9A-Za-z.-]+)?$') {
            throw "Downloaded latest binary has no concrete release version: ${actualVersion}"
        }
    } elseif ($actualVersion -ne $Version) {
        throw "Downloaded binary version ${actualVersion} does not match requested ${Version}"
    }
    if ($handshakeVersion -ne $actualVersion) {
        throw "Downloaded binary reports inconsistent version identity"
    }
    if (($handshakeSourceRevision -ne $sourceRevision) -or
        ($handshakeDirty -isnot [bool]) -or
        ($handshakeDirty -ne $dirty)) {
        throw "Downloaded binary reports inconsistent release provenance"
    }
    if (($sourceRevision -notmatch '^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$') -or
        ($dirty -isnot [bool]) -or $dirty) {
        throw "Downloaded binary has invalid release provenance"
    }

    $cognitionHelp = (& $candidate cognition --help 2>&1 | Out-String)
    foreach ($command in @("status", "query", "generate-ignore", "confirm-ignore", "scan-set", "scan-formats", "scan-policy-stage", "scan-policy-confirm", "scan-prepare", "update")) {
        if ($cognitionHelp -notmatch [regex]::Escape($command)) {
            throw "Downloaded binary is missing cognition command: ${command}"
        }
    }

    Move-Item -LiteralPath $candidate -Destination $target -Force
} finally {
    Remove-Item -LiteralPath $candidate -Force -ErrorAction SilentlyContinue
}

$userPath = [Environment]::GetEnvironmentVariable("PATH", "User")
if ($userPath -notlike "*$InstallDir*") {
    [Environment]::SetEnvironmentVariable("PATH", "$userPath;$InstallDir", "User")
    $env:PATH = "$env:PATH;$InstallDir"
}
Write-Host "==> Installed ${target}"

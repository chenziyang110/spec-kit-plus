#!/usr/bin/env bash
set -euo pipefail

repo="${SPECIFY_RUNTIME_REPO:-chenziyang110/spec-kit-plus-releases}"
version="${SPECIFY_RUNTIME_VERSION:-latest}"
binary="specify-runtime"

if [[ "$version" != "latest" && ! "$version" =~ ^v[0-9]+(\.[0-9]+){2}([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "SPECIFY_RUNTIME_VERSION must be latest or a concrete release tag such as v0.6.6" >&2
  exit 1
fi

case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
  linux) os="linux" ;;
  darwin) os="darwin" ;;
  mingw*|msys*|cygwin*)
    echo "On Windows, use tools/specify-runtime/install.ps1" >&2
    exit 1
    ;;
  *) echo "Unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  x86_64|amd64) arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

asset="${binary}-${os}-${arch}"
if [[ "$version" == "latest" ]]; then
  github_url="https://github.com/${repo}/releases/latest/download/${asset}"
else
  github_url="https://github.com/${repo}/releases/download/${version}/${asset}"
fi

# Official public release assets by default; custom mirrors are opt-in.
if [[ -n "${SPECIFY_RUNTIME_DOWNLOAD_MIRRORS:-}" ]]; then
  IFS=',' read -r -a url_templates <<< "${SPECIFY_RUNTIME_DOWNLOAD_MIRRORS}"
else
  url_templates=(
    "{github_url}"
  )
fi

if [[ -n "${SPECIFY_RUNTIME_INSTALL_DIR:-}" ]]; then
  install_dir="$SPECIFY_RUNTIME_INSTALL_DIR"
elif [[ -w /usr/local/bin ]]; then
  install_dir="/usr/local/bin"
else
  install_dir="${HOME}/.local/bin"
fi

mkdir -p "$install_dir"
target="${install_dir}/${binary}"
candidate="$(mktemp "${install_dir}/.${binary}.XXXXXX")"
trap 'rm -f "$candidate"' EXIT

echo "==> Downloading ${asset} (${#url_templates[@]} source(s))"
download_ok=0
for template in "${url_templates[@]}"; do
  template="${template// /}"
  [[ -z "$template" ]] && continue
  url="${template//\{github_url\}/$github_url}"
  url="${url//\{repo\}/$repo}"
  url="${url//\{version\}/$version}"
  url="${url//\{filename\}/$asset}"
  echo "    trying ${url}"
  if command -v curl >/dev/null 2>&1; then
    if curl -fsSL --retry 2 --connect-timeout 20 "$url" -o "$candidate"; then
      download_ok=1
      break
    fi
  elif command -v wget >/dev/null 2>&1; then
    if wget -q --tries=2 --timeout=20 "$url" -O "$candidate"; then
      download_ok=1
      break
    fi
  else
    echo "curl or wget is required" >&2
    exit 1
  fi
  rm -f "$candidate"
  candidate="$(mktemp "${install_dir}/.${binary}.XXXXXX")"
done
if [[ "$download_ok" -ne 1 ]]; then
  echo "Failed to download ${asset} from all configured sources" >&2
  exit 1
fi
chmod 0755 "$candidate"

handshake="$("$candidate" api handshake --format json)"
if [[ "$handshake" != *'"cognition.closeout.recovery.v1"'* ]]; then
  echo "Downloaded binary lacks required cognition closeout recovery capability" >&2
  exit 1
fi
if [[ "$handshake" != *'"cognition.closeout.path-recovery.v1"'* ]]; then
  echo "Downloaded binary lacks required cognition closeout path recovery capability" >&2
  exit 1
fi
if [[ "$handshake" != *'"cognition.closeout.quarantine"'* ]]; then
  echo "Downloaded binary lacks required cognition closeout quarantine capability" >&2
  exit 1
fi
if [[ "$handshake" != *'"cognition.worker-delta.v1"'* ]]; then
  echo "Downloaded binary lacks required worker cognition delta capability" >&2
  exit 1
fi
if [[ "$handshake" != *'"cognition.closeout.binding.v1"'* ]]; then
  echo "Downloaded binary lacks required cognition closeout binding capability" >&2
  exit 1
fi
if ! "$candidate" api ensure --capabilities cognition.scope-availability.v2,learning.applicability.v1,cognition.closeout.binding.begin,cognition.closeout.binding.seal,cognition.closeout.binding.check --format json >/dev/null; then
  echo "Downloaded binary lacks required scoped cognition or Learning applicability capability" >&2
  exit 1
fi
if ! "$candidate" api ensure --capabilities cognition.scoped-register,cognition.scoped-registration.v1 --format json >/dev/null; then
  echo "Downloaded binary lacks required scoped cognition registration capability" >&2
  exit 1
fi
for capability in "do.start" "do.record" "do.validate" "do.finish" "do.resume" "do.show" \
  "playbook.find" "playbook.show" "playbook.update" "playbook.validate" \
  "do.prepare" "do.next" "do.complete" "playbook.metrics" "do.scoped-recovery.v1"; do
  if [[ "$handshake" != *"\"${capability}\""* ]]; then
    echo "Downloaded binary lacks required project operation capability: ${capability}" >&2
    exit 1
  fi
done
for capability in "cognition.expansion.snapshot.v2" "cognition.claim-evidence.page.v1" "cognition.catalog.snapshot.v1"; do
  if [[ "$handshake" != *"\"${capability}\""* ]]; then
    echo "Downloaded binary lacks required cognition snapshot capability: ${capability}" >&2
    exit 1
  fi
done
for e2e_action in init status compact desktop-gui-evidence.v1 final-conclusion.v1 task-show scope-add task-start task-submit review-start review-submit task-accept reopen close; do
  if [[ "$handshake" != *"\"e2e.${e2e_action}\""* ]]; then
    echo "Downloaded binary lacks E2E verified handoffs: e2e.${e2e_action}" >&2
    exit 1
  fi
done
if [[ "$handshake" != *'"discussion.import-material"'* || "$handshake" != *'"discussion.read-material"'* ]]; then
  echo "Downloaded binary lacks complete discussion source-material reading support" >&2
  exit 1
fi
if [[ "$handshake" != *'"protocol_version":"specify-runtime.v1"'* || "$handshake" != *'"api.ensure"'* || "$handshake" != *'"api.pack"'* || "$handshake" != *'"artifact.catalog"'* || "$handshake" != *'"artifact.checklist"'* || "$handshake" != *'"artifact.delete"'* || "$handshake" != *'"artifact.list"'* || "$handshake" != *'"artifact.patch"'* || "$handshake" != *'"artifact.patch-batch"'* || "$handshake" != *'"artifact.prepare"'* || "$handshake" != *'"artifact.restore"'* || "$handshake" != *'"artifact.scaffold"'* || "$handshake" != *'"artifact.show"'* || "$handshake" != *'"artifact.show-many"'* || "$handshake" != *'"artifact.submit"'* || "$handshake" != *'"cognition.archive-incompatible-store"'* || "$handshake" != *'"cognition.closeout.inspect"'* || "$handshake" != *'"cognition.closeout.repair"'* || "$handshake" != *'"cognition.run"'* || "$handshake" != *'"cognition.scan-packet"'* || "$handshake" != *'"implement.task-reopen"'* || "$handshake" != *'"test-design.recover"'* || "$handshake" != *'"validate.spec"'* || "$handshake" != *'"workflow.show"'* || "$handshake" != *'"workflow.ensure"'* || "$handshake" != *'"workflow.enter"'* || "$handshake" != *'"workflow.next"'* || "$handshake" != *'"workflow.complete-stage"'* || "$handshake" != *'"workflow.transition"'* || "$handshake" != *'"workflow.reopen"'* || "$handshake" != *'"workflow.block"'* || "$handshake" != *'"workflow.reconcile-blocker"'* || "$handshake" != *'"workflow.resolve"'* || "$handshake" != *'"workflow.closeout"'* ]]; then
  echo "Downloaded binary failed the specify-runtime API handshake" >&2
  exit 1
fi
version_info="$("$candidate" version --format json)"
release_cli_version="$(printf '%s' "$version_info" | sed -n 's/.*"cli_version":"\([^"]*\)".*/\1/p')"
handshake_cli_version="$(printf '%s' "$handshake" | sed -n 's/.*"cli_version":"\([^"]*\)".*/\1/p')"
source_revision="$(printf '%s' "$version_info" | sed -n 's/.*"source_revision":"\([^"]*\)".*/\1/p')"
handshake_source_revision="$(printf '%s' "$handshake" | sed -n 's/.*"source_revision":"\([^"]*\)".*/\1/p')"
release_dirty="$(printf '%s' "$version_info" | sed -n 's/.*"dirty":\([^,}]*\).*/\1/p' | tr -d '[:space:]')"
handshake_dirty="$(printf '%s' "$handshake" | sed -n 's/.*"dirty":\([^,}]*\).*/\1/p' | tr -d '[:space:]')"
if [[ "$version" == "latest" ]]; then
  if [[ ! "$release_cli_version" =~ ^v[0-9]+(\.[0-9]+){2}([.-][0-9A-Za-z.-]+)?$ ]]; then
    echo "Downloaded latest binary has no concrete release version: ${release_cli_version:-missing}" >&2
    exit 1
  fi
elif [[ "$release_cli_version" != "$version" ]]; then
  echo "Downloaded binary version ${release_cli_version:-missing} does not match requested ${version}" >&2
  exit 1
fi
if [[ "$handshake_cli_version" != "$release_cli_version" ]]; then
  echo "Downloaded binary reports inconsistent version identity" >&2
  exit 1
fi
if [[ "$handshake_source_revision" != "$source_revision" || "$handshake_dirty" != "$release_dirty" ]]; then
  echo "Downloaded binary reports inconsistent release provenance" >&2
  exit 1
fi
if [[ ! "$source_revision" =~ ^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$ || "$release_dirty" != "false" ]]; then
  echo "Downloaded binary has invalid release provenance" >&2
  exit 1
fi
cognition_help="$("$candidate" cognition --help 2>&1)"
for command in status query generate-ignore confirm-ignore scan-set scan-formats scan-policy-stage scan-policy-confirm scan-prepare update; do
  if [[ "$cognition_help" != *"$command"* ]]; then
    echo "Downloaded binary is missing cognition command: ${command}" >&2
    exit 1
  fi
done

mv -f "$candidate" "$target"
echo "==> Installed ${target}"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) echo "Add ${install_dir} to PATH to use specify-runtime." ;;
esac

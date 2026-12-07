# Share a reviewed team SOP

`specify-runtime sop` is an opt-in import, not a shared runtime store. Put a
sanitized SOP bundle in a reviewed, version-controlled team checkout. Normal Do
and Learning commands never discover or read it automatically. The destination
uses its own project-pinned runtime, policy, scripts, and evidence.

## Prepare one portable record

A version 1 bundle is a UTF-8 JSON file with up to 64 named records. Use an
exact lowercase record ID. A record carries either a `learning` note or a
`playbook` definition, never both. For example, `sop/release.json`:

```json
{
  "schema_version": 1,
  "records": {
    "qa-handoff": {
      "learning": {
        "type": "project_constraint",
        "summary": "Package handoff includes a QA report.",
        "action": "Before reporting delivery, verify the report exists and link to it.",
        "operation": "package"
      }
    }
  }
}
```

`learning.type` is `project_constraint` or `user_preference`; `operation` is an
optional destination routing hint. A `playbook` record is a portable Do method
definition using project-relative paths and local actions/checks. Referenced
scripts and source files must already exist in the destination. Do not include
protected bindings, credentials, machine paths, source-project Learning refs,
session or usage receipts, or private build outputs. The import is not an
exporter or a substitute for human review of the bundle.

Use `api ensure --capabilities sop.preview,sop.import --format json` to check the
runtime and `api schema team-sop-bundle.v1 --format json` to inspect the input.

## Preview, review, then import

Run from the destination root using its project-pinned `specify-runtime`. Use
the actual reviewed checkout in place of `TEAM_CHECKOUT` and the exact
bundle-relative filename and record ID:

```text
specify-runtime sop preview --source-root TEAM_CHECKOUT --bundle sop/release.json --id qa-handoff --project-root . --format json
```

Review the selected record in `data`, including substitutions when
`data.redacted` is true. Preview is read-only. To accept that exact preview,
copy its `data.selection_sha256` (not `data.bundle_sha256`) into the import
command:

```text
specify-runtime sop import --source-root TEAM_CHECKOUT --bundle sop/release.json --id qa-handoff --project-root . --selection-sha256 PREVIEW_DIGEST --format json
```

The selection digest is a consistency check, not a signature or permission.
Changes to the bundle, selected record, destination policy, or reviewed local
method revision require a new preview. If the preview has `data.current_method`,
also supply its `base_digest` as `--base-digest` to review against that exact
local revision.

Imports write only to the destination. Learning remains a candidate for local
review; playbooks remain proposals until verified with the destination's own
scripts and checks. Import does not run a script, create a Do session, transfer
proof, or replace a verified local method. Inspect the result using its
`data.show_argv` when present.

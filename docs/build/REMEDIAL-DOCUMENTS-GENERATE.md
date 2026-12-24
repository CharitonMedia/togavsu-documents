# Proposed module assignment: Documents generation provider

Task ID: `b3-remedial-documents-generate`.

Planning only. No product code until the exact task contract is locked and approved.

## Re-scoped after PR 19

PR 19 merged the `documents.generate.v1` provider on 2026-12-24. It covers most of the original assignment:

| Original criterion | State on main |
|---|---|
| 1. Declare and serve the contract | Done by PR 19 (MOD-DOC-40). |
| 2. Validate the caller, matter, template and inputs; return file ID, version and hash | Validation done by PR 19 (MOD-DOC-41 to 43). The answer has no version or hash. |
| 3. Correct matter folder, linked to the template, `shared_with_client=false` | Done. |
| 4. No separate `attorney_only` control | Not done. |
| 5. Tests | Done for what PR 19 built (MOD-DOC-40 to 45). Nothing covers the two open items. |

This PR now delivers only the two open items.

## Scope

### A. File version and hash in the `generate` answer

Each entry in `result.files` gains three fields, read from the core's version record for the generated file:

```json
{"file_id": "<uuid>", "template_id": "<id>", "arrival_name": "entry-of-appearance-2026-01-05.docx",
 "version_id": "<uuid>", "version_number": 1, "sha256": "<hex>"}
```

- The fields are additions, so the contract stays `documents.generate.v1`.
- `docs/contracts/documents.generate.v1.md` changes. The Workflows repository keeps the same text and must take the same change.
- A repeat of a request answers with the version the run made, not the file's newest version, so the same `request_id` always gets the same version and hash. `arrival_name` is still read from the core at the time of the repeat.

### B. Remove the template's `attorney_only` control

Core Share with Client becomes the only control over what a client sees.

- Remove the "Outputs are firm only" checkbox and the "Firm only" tag from `pages/templates.html`.
- Remove `attorney_only` from the template API input and output (`library.go`).
- The generator stops sending `attorney_only` when it publishes drafts (`generate.go`). It still sends `shared_with_client: false`.
- New migration `0009` drops `templates.attorney_only`.
- `docs/SPEC.md`: the `templates` data line, the output rule in the generation section and MOD-DOC-18 stop mentioning `attorney_only`.

## Acceptance

1. A successful `generate` answer carries `version_id`, `version_number` and `sha256` for the file, and they match the core's version record for it.
2. A repeat with the same `request_id` answers with the same three values, including after a later version is added to the file.
3. The contract text in this repository describes the new fields.
4. The template form and list show no firm-only control or tag, and the template API neither accepts nor returns `attorney_only`.
5. A generated draft is published with `shared_with_client=false` and without the module sending `attorney_only`.
6. After migration `0009`, `templates` has no `attorney_only` column, and templates that had it set still load and generate.
7. Tests cover 1, 2, 4, 5 and 6. No existing test is skipped or deleted; tests that assert the old flag are changed to assert its absence.

## Open questions

1. **Does the core keep `attorney_only` on files?** The module also reads the core's own field in two places that are not template controls: `writable` in `versions.go` probes write access by patching a file with its own `attorney_only` value, and "Copy as new file" carries the source file's value to the copy. If the core is dropping the field, both must change in this PR. If the core keeps it, they are outside this scope.
2. **Templates already marked firm only.** Dropping the column means their future outputs are no longer firm only. They still default to Share with Client off. Files already generated keep whatever the core has on them.
3. **Field names.** `version_id`, `version_number` and `sha256` follow the core's version record. Workflows must agree before the contract text changes.

## Non-goals

No change to the provider's validation, refusal codes or repeat handling beyond the added fields. No template-engine rewrite, new document store, live client data, release publication or deployment. The defects PR 19 listed and left open (`run` answering "not found" for any database error, duplicate files after a `files:bulk` network failure, stale parts of `docs/SPEC.md`) are not part of this task.

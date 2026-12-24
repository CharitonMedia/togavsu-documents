# Proposed module assignment: Documents generation provider

Task ID: `b3-remedial-documents-generate`.

Planning only. No product code until the exact task contract is locked and approved.

## Scope

Implement the real `documents.generate.v1` provider using the existing template/generation engine. Generated core files default to Share with Client OFF. Remove the module-side `attorney_only` UI/control as a second client-visibility mechanism.

## Acceptance

1. Documents declares and serves `documents.generate.v1` with a versioned schema and manifest/provider registration accepted by current core.
2. The provider validates caller permissions, matter, template and input fields; uses the existing generation engine; returns a core file ID/version/hash and useful status.
3. Generated documents are saved in the correct core matter folder, linked to their source template and default to `shared_with_client=false`.
4. No separate `attorney_only` control is exposed or used as a client-sharing veto. Core Share with Client is the sole publication control.
5. Tests cover provider registration, authorized/denied calls, invalid template/fields, generated-file readback, idempotent retry and default-private behavior.

## Non-goals

No template-engine rewrite, new document store, live client data, release publication or deployment.

# documents.generate.v1

Documents provides this contract and Workflows consumes it. The Workflows repository keeps the same text. A change here is a change to both.

Workflows calls the core at `POST /api/v1/modules/contracts/documents.generate.v1/{operation}`. The core signs the body and posts it to Documents, with the person's context token when there is one. Both operations need a firm user's context token.

Every answer is HTTP 200 with `ok` true or false. A bad signature is HTTP 401.

## `list_templates`

Request:

```json
{"request_id": "<uuid>", "input": {}}
```

Answer, active templates only, sorted by name:

```json
{"ok": true, "result": {"templates": [
  {"template_id": "<id>", "name": "Entry of appearance", "kind": "template", "practice_area_ids": ["<id>"]}
]}}
```

## `generate`

Request. `on_behalf_of_user_id` is optional and informational. The person in the context token is always the author.

```json
{"request_id": "<uuid>", "input": {
  "template_id": "<id>",
  "matter_id": "<uuid>",
  "inputs": {"<token>": "<text value>"},
  "on_behalf_of_user_id": "<uuid or null>"
}}
```

Keys in `inputs`:

- a template token, such as `school_name`
- `answers.<question>` for a template question
- `client_contact_id` to choose the client when the matter has more than one

All values are strings. A yes or no value is `"yes"` or `"no"`. A date is `"YYYY-MM-DD"`. An empty `inputs` object is valid.

Answer. `files` always holds exactly one file, the DOCX:

```json
{"ok": true, "result": {"run_id": "<id>", "files": [
  {"file_id": "<uuid>", "template_id": "<id>", "arrival_name": "entry-of-appearance-2026-01-05.docx"}
]}}
```

## Refusals

```json
{"ok": false, "error": {"code": "missing_input", "message": "<plain words for staff>", "missing": [
  {"token": "client_contact_id", "label": "Client", "type": "choice", "required": true,
   "choices": [{"value": "<uuid>", "label": "Avery Sample"}]},
  {"token": "school_name", "label": "school_name", "type": "text", "required": true, "choices": []}
]}}
```

- `missing` is present only with `missing_input`. It is the full list of values to send on the next call, including any that were sent correctly this time. Values are never saved, so the caller sends all of them again.
- `type` is `text`, `long_text`, `number`, `money`, `date`, `yes_no`, or `choice`. `choices` is empty unless `type` is `choice`.

| Code | Meaning |
| --- | --- |
| `missing_input` | The matter can't fill every value. See `missing`. |
| `template_archived` | The template, or a part it uses, is archived. |
| `not_found` | The template doesn't exist, or the person can't open the matter. |
| `not_allowed` | No context token, an invalid one, or a person who isn't firm staff. |
| `invalid_input` | The request or the template is wrong. Sending it again won't help until one is fixed. |
| `unsupported` | Unknown operation, or the template needs a repeating list, which only the Documents screen can collect. |
| `unavailable` | Temporary. Safe to try again. |

## Repeats

The same caller and `request_id` never make a second document once one has been made: the first result comes back. A refusal is not kept, so the same `request_id` may be sent again with new `inputs`. A call that arrives while the first is still running gets `unavailable`.

There is no package support, no `run_status` operation, and no `document.generated` event.

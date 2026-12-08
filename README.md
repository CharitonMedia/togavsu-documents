# Togavsu Documents and templates

A firm's Word template with `{{matter_case_number}}` and `{{attorney_bar_number}}` in it comes out of Togavsu filled from the matter, the client's name and address included. Each run saves new draft files on that matter. A run with any token still blank is refused; the error names the template and the token.

Staff also download a matter's files as one zip and compare old file versions line by line. The module makes no internet connections.

## Installing the module

An admin installs **Documents and templates** from **Administrative > Modules and marketplace**. A firm without marketplace access downloads `documents.signed.json` from this repository's release page and uploads it under **Install from a file**. Nine of the eleven permissions are required:

| Permission | Required | Why |
| --- | --- | --- |
| `matters:read` | yes | Fill tokens from the matter, its parties, and its custom fields |
| `contacts:read` | yes | Fill party names and current addresses |
| `files:read` | yes | Read template bodies; read versions for zips and compare |
| `files:write` | yes | Save templates, drafts, and version copies; set draft or final |
| `settings:read` | yes | Read county names, practice areas, party roles, and custom field definitions |
| `firm:read` | yes | Fill the firm's name, address, phone, email, and website; date in the firm's time zone |
| `users:directory` | yes | Fill the responsible attorney's name; list attorneys for profiles |
| `events:read` | yes | Notice when a generated or template file changes status or goes to the trash |
| `events:write` | yes | Add one timeline line per generation run and per zip download |
| `editor:run` | no | Make a PDF beside each draft. Declined, output is DOCX only |
| `doc_tender:read` | no | Offer a category for each template's output and show Doc Tender status on drafts |

The module's card holds four settings. Defaults are `docx` output for new templates, a 25-template cap per package, `folders` zip layout, and a 30-day drafts widget. The nightly backup covers the module's records along with the rest of the Togavsu database.

Documents is free for a firm's own practice. Hosting it for other firms takes a paid license; see [LICENSE](LICENSE).

## Build the library

Open **Templates** in the sidebar. Upload a DOCX or start a blank template. A DOCX already on a matter becomes a template through **Version tools > Save as template**. Templates have to be DOCX, so open a DOC, ODT, or RTF in the editor first and save it there; it saves as DOCX.

Each time someone saves a template's body, its history gets a new version.

**Tokens** are lower-case names in double braces: `{{client_full_name}}`, `{{matter_number}}`, `{{firm_name}}`, `{{today_long}}`. Togavsu fills the ones it knows from the matter and its parties, the firm profile, and the responsible attorney. Custom fields work as `{{matter_cf_<key>}}` and `{{client_cf_<key>}}`. A token Togavsu doesn't know turns into a blank that staff type on the form.

**Slots** pull in shared text. A paragraph holding only `{{slot:caption}}` gets replaced with a component, such as a caption, a signature block, a certificate of service, or letterhead. Before anyone relies on a new template, press **Check template**; it lists the tokens and slots it found and any component problem.

## Generate a draft

On a matter, choose **New from template**. Anywhere else, use **Quick create > Document from template** and pick the matter. The form shows each token's value and where it came from. Type the rest. When the matter has two clients, pick which one fills the client tokens.

A package is an ordered set of templates filled from one form, such as an estate plan. Togavsu saves every document in it or none of them.

What staff type on the form goes into the document and nowhere else.

Doc Tender names and files each new draft like any other arrival. Template files stay out of Doc Tender.

The **Generated drafts** tab and its home-screen widget list drafts newest first; click a row on the widget to see that matter's drafts. **Mark final** changes the status tag without renaming the file. To undo it, use the **Final** filter and **Mark draft**.

The **Output** choice on the template form offers DOCX and PDF together only after an admin approves the `editor:run` permission. Until then it's greyed out with "Needs the editor permission." When a PDF fails and its DOCX saves, the run shows **Retry PDF**.

## Download a matter

**Download files as zip** takes the whole matter, one folder, or files you pick. The choices:

- a status filter (draft, final, executed, filed, or received) and a category filter
- current versions only, or every version
- Markdown copies on or off
- folders, or one flat list

There's no size cap. The file is named `<matter number>-documents-<date>.zip`. Togavsu logs each file in it as a download and writes one line on the matter timeline for the whole zip. If you picked a quarantined file, the page asks whether to include it.

## Old versions

On a matter, open **Version tools** and pick a file. Anyone who can edit that file can put a note and a label (sent, signed, filed, reviewed, or other) on any version. **Compare** marks the lines added and removed between two versions, read from their Markdown copies. **Copy as new file** turns an old version into a new file named `<name> (from v<n>)`.

## Attorney profiles

Admins keep each attorney's bar number, bar state, courtesy title, and signature line under **Templates > Attorney profiles**. Togavsu fills `{{attorney_courtesy_name}}` only when an admin typed a title. With none, staff type the title and last name, such as "Ms. Avery," on the form.

Only admins open **Attorney profiles** and **Release** (below). Accountant and client sign-ins get no module pages at all, and a staff member walled off a matter sees none of its drafts.

## What templates can't do

- Templates are fixed text with tokens and slots. There are no conditional sections and no repeating blocks.
- A component can't hold pictures, hyperlinks, footnotes, endnotes, comments, or numbered lists. Saving one is refused, and the error names the part.
- No token reads a Social Security number or an EIN. Type it on the form or in the editor; the module doesn't store it.
- Intake questionnaire answers don't fill tokens.
- The library starts empty. Bring templates from another system in as DOCX uploads.

## Trash and removal

Togavsu won't purge a trashed file this module still tracks. An admin frees it under **Templates > Release**. Releasing a template's body deletes the template too, after the admin types its name.

An admin removes the module by typing `documents` under **Remove** on the **Documents and templates** card. Removal locks the module's records until a reinstall picks them up. Picking **Delete data** as well erases them, after a fresh backup. Removal leaves the template and draft files in Togavsu.

## For developers

The full specification is [docs/SPEC.md](docs/SPEC.md). `/m/documents/api/openapi.json` lists the JSON endpoints the page forms post to. A call made with a user's context token sees only what that user could see, walls included.

```
go vet ./...
TOGAVSU_TEST_DATABASE_URL=postgres://postgres:pg@127.0.0.1:5432/postgres?sslmode=disable go test -race ./...
docker build -t togavsu-documents .
```

Set up the URL as the [module kit's testing section](https://github.com/CharitonMedia/togavsu/blob/main/docs/modules/MODULE-KIT.md#testing-with-coretest) describes. The tests add a `togavsu_documents` database on that server. `go.mod` pins the core commit whose module kit this module builds against.

Sign a package with `documents package -key <seed file> -out documents.signed.json`. Key files work as the [module kit](https://github.com/CharitonMedia/togavsu/blob/main/docs/modules/MODULE-KIT.md#cmdtogavsu-module) describes; Chariton Media's own key is trusted by default. The image digest in `package/togavsu-module.yaml` stays all zeros in this repository; the core's release signing script writes the published image's digest in before it signs.

Before you attach a template or draft to an [issue](https://github.com/CharitonMedia/togavsu-documents/issues), swap its client names for made-up ones.

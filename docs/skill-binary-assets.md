# Binary assets in skills

A skill is a directory: `SKILL.md` plus whatever supporting files the author
shipped — `assets/logo.png`, `fonts/Inter.woff2`, `weights/model.safetensors`.
Until DO-375 every one of those binary files was silently dropped on the way in,
so a skill that referenced an image or a font arrived incomplete and broke at
use time.

## Root cause

`skill_file.content` is `TEXT NOT NULL`. Two independent constraints made a
binary payload impossible to store there:

- PostgreSQL rejects a non-UTF-8 string in a TEXT column (SQLSTATE 22021).
- The daemon/server hop is JSON. `encoding/json` rewrites every invalid UTF-8
  byte to U+FFFD, so the bytes are already gone before the column is reached.

Both import paths therefore skipped binary files (`IsLikelyBinaryFilePath`), and
the web packer that builds a `.skill` archive from a local folder skipped them
too. The runtime-local sync had the same guard, plus a content-level check
(`utf8.Valid` + NUL-free) for files whose extension was not on the list.

## Storage

Migration `781_skill_file_binary` adds one nullable column:

```sql
ALTER TABLE skill_file ADD COLUMN binary_content BYTEA NULL;
```

`binary_content` is the discriminator:

| `binary_content` | meaning | `content` |
|---|---|---|
| `NULL` | text file | the body |
| non-NULL | binary asset | empty string |

Exactly one of the two is populated, and only `UpsertSkillFile` writes the
table — through the single helper `skillFileWriteParams`
(`server/internal/handler/skill_create.go`), which is the one place that decides
which column carries the body. A malformed base64 payload becomes an empty
binary asset rather than text, so a corrupt request cannot overwrite a file with
garbage that looks valid.

`ListSkillFileMetadata` computes size and hash over
`coalesce(binary_content, convert_to(content, 'UTF8'))`, so a binary asset
reports its real byte length and digest instead of the empty placeholder.

## Wire format

JSON has no byte string, so a binary asset travels base64-encoded in a new
`content_base64` field that sits beside `content` on every skill-file shape:

| Shape | Where |
|---|---|
| `CreateSkillFileRequest` | client → server (create/update/import) |
| `SkillFileResponse` | server → client |
| `SkillFileData` | server → daemon (task claim) |
| `AgentSkillFileData` | service → daemon payload |
| `SkillFileContextForEnv` | daemon internal, before the write |
| `skillVersionFile` | `skill_version.files` JSONB snapshot |

`content_base64` is `omitempty` and additive: an older daemon ignores it, and a
newer daemon talking to an older server simply sees no binary assets (the field
is absent). Text files keep `content` exactly as before, so no existing payload
changes shape.

## Classification: bytes, not extension

`skill.IsBinaryBytes(data)` is the single rule: a payload is text when it is
valid UTF-8 **and** contains no NUL byte; everything else is a binary asset.
Both conditions matter — `encoding/json` corrupts invalid UTF-8, and the
server-side write path strips NUL bytes (`sanitizeNullBytes`), so UTF-16LE text
would otherwise come back different.

The extension blacklist (`IsLikelyBinaryFilePath`) survives only where the bytes
are not read anyway — a directory walk deciding whether to descend, a size
pre-check on tree metadata — and as the frontend's mirror of the rules. Where
the bytes are in hand, the bytes decide. A `.safetensors` with no listed
extension is binary; a `.md` with a NUL is binary; a valid-UTF-8 file with an
unlisted extension stays text and still round-trips exactly.

## Import paths

- **Archive / URL** (`skill_import_archive.go`, `skill.go`): every entry is read
  as bytes and handed to `importedSkill.addFile`, which classifies and stores.
  The archive itself is never held whole in memory: `ParseMultipartForm` keeps
  32 MiB in RAM and spills the rest to a temp file, and `zip.NewReader` reads
  over that spooled `multipart.File` (an `io.ReaderAt`).
- **Local folder** (`packages/core/skills/pack-archive.ts`): the packer no longer
  filters binary members; it zips their exact bytes.
- **Runtime-local** (`daemon/local_skills.go`): the file is read once, then
  classified the same way; both the discovery pass (`includeContent=false`) and
  the sync pass read it, so the two agree on bundle membership.

## Materialisation (use time)

A stored asset is only useful if it reaches the runtime. `execenv` writes
`SkillFileContextForEnv.Bytes()` — the decoded base64 payload for a binary
asset, the content string otherwise — in all three writers
(`context.go`, `qwenpaw_workspace.go`) and the receipt hash reads the file back
from disk, so it hashes what was actually written.

## Hashing

`skillbundle.File` gains `ContentBase64`. `BuildManifest` hashes the **decoded
bytes** and reports their length, and tags the hashed bytes part
(`base64:` prefix) so a text file cannot collide with a binary file of the same
path. The text encoding is byte-identical to the pre-DO-375 framing, so existing
manifests and daemon skill caches stay valid across the upgrade.

## Limits

Binary assets are large, so the caps are sized for them and are identical on
every path (server importer, daemon local importer, web packer):

| Limit | Value | Where |
|---|---|---|
| per file | 100 MiB | `maxImportFileSize`, `maxLocalSkillFileSize`, `MAX_SKILL_FILE_BYTES` |
| per bundle | 200 MiB | `maxImportTotalSize`, `maxLocalSkillBundleSize`, `MAX_SKILL_BUNDLE_BYTES` |
| archive upload | 256 MiB | `maxImportArchiveUploadSize`, `MAX_SKILL_ARCHIVE_BYTES` |
| file count | 512 | unchanged |

Memory is bounded by the per-file cap: a file's bytes are held once while it is
written to the column. The archive is streamed; the JSON response that echoes a
binary asset back to the client is base64 (4/3 of the bytes) and is the one
place a large asset is held twice. A 100 MiB asset is therefore ~130 MiB of
transient memory on a read — acceptable, but the reason the caps are not larger.

A cap breach is a **loud** failure on every explicit-import path — archive,
URL and the web packer all reject with a readable error naming the file and the
limit (413 on the server, `too_large` in the packer). The one deliberate
skip remains the daemon's background scan of runtime-local skill directories,
where an oversized file is dropped silently because the user never asked to
import it as a single action.

## Known gaps

- **No `.skill` export exists.** The repo has an importer and a packer used by
  the create dialog, but no endpoint or CLI command that exports a stored skill
  as an archive. The "export" in the original report could not be reproduced as
  a code path; the round trip that exists (import → store → materialise) is
  covered instead.
- The web file editor shows a binary asset as a read-only row. It cannot render
  or edit the bytes; a client that wants them uses `content_base64`.
- `skill_version` snapshots store binary as base64 inside JSONB, so a version
  row costs 4/3 of the asset size.
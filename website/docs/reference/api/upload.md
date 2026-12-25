---
title: Upload API
description: Upload the files of a version to staging, then publish them atomically.
sidebar_label: Upload
---

A version is published in two steps: upload each file to the staging area of the version, then publish it. Publishing checks the staged files as a whole and makes the version visible in one operation; until then, nothing is public. The concept is explained in [Staging and publish](../../concepts/staging-and-publish.md); the client that does it for you is [localrectl](../localrectl.md). Files larger than 200 MiB are sent as a [large file upload](#large-file-upload).

```mermaid
sequenceDiagram
  participant C as Client (CI, localrectl)
  participant S as local-registry
  C->>S: PUT …/files/registry.yaml
  C->>S: PUT …/files/NAME for each file (X-Checksum-Sha256)
  C->>S: PUT …/files/artifacts.json (optional, last)
  C->>S: POST …/publish?latest=true
  S-->>C: 200 {"product","version","files","latest"}
```

## Authentication

Both routes require the upload token configured on the server (`LOCAL_REGISTRY_UPLOAD_TOKEN` or `upload-token`), sent as a bearer token. It is checked in constant time, before anything else.

```
Authorization: Bearer <token>
```

| Situation | Answer |
| --- | --- |
| The server has no token configured | `403 upload is disabled: no token configured` |
| Header missing, another scheme, or wrong token | `401 invalid or missing bearer token`, with `WWW-Authenticate: Bearer` |

Every attempt is recorded in the [audit log](../../operations/audit-log.md), refused ones included; the token itself never is, only its `token_id`.

Send the header on curl's standard input, so the token does not appear in the process list:

```sh
auth() { printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN"; }
auth | curl -fsS -H @- …
```

## Upload a file

`PUT /{product}/artifacts/{version}/files/{name}`

Streams one file into the staging area of `<product>/<version>`. Nothing is visible before publish.

| Parameter | In | Description |
| --- | --- | --- |
| `product` | path | Product name. `products`, `capabilities` and `whoami` are reserved. |
| `version` | path | Version name. `latest`, `artifacts.json`, `artifacts.goreleaser.json`, `release.json` and `index.json` are refused. |
| `name` | path | Published file name. `artifacts.goreleaser.json`, `release.json` and `index.json` are reserved: the server writes them. |
| `Authorization` | header | `Bearer <token>`. |
| `X-Checksum-Sha256` | header, optional | Expected sha256 of the body, hex, any case. A mismatch refuses the file (`422`) and keeps nothing. |
| body | — | Raw file content (`curl -T file`). Not multipart: `curl -F` would store the multipart envelope. |

```sh
f=billing-db-migrations_1.0.0.tar.gz
auth | curl -fsS -H @- -H "X-Checksum-Sha256: $(shasum -a 256 "$f" | cut -d' ' -f1)" \
  -T "$f" "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/files/$f"
```

`201 Created`:

```json
{
  "name": "billing-db-migrations_1.0.0.tar.gz",
  "size": 2311,
  "sha256": "6c08926d953d80ba627847e1b3eaa893e6040e239a197083f83cda85341baa00"
}
```

| Field | Content |
| --- | --- |
| `name` | File name in staging. |
| `size` | Bytes received. |
| `sha256` | sha256 of the bytes received, hex. |

Behaviour:

- The body is streamed to `bin.local/.uploads-tmp/`, then moved into staging once complete and checked. An interrupted or refused upload leaves nothing behind.
- Uploading the same name again replaces the staged file.
- `registry.yaml` is validated on receipt (see [registry.yaml](../registry-yaml.md)); `CHANGELOG.md` must be UTF-8 text of at most 1 MiB.
- **`artifacts.json`, when you send one, must be uploaded last.** On receipt, every file it publishes must already be staged, with the sha256 of its `extra.Checksum`. Uploading it again checks it again.
- The request may last up to 30 minutes.

Errors, in the order they are checked:

| Status | Message |
| --- | --- |
| `403`, `401` | See [Authentication](#authentication). |
| `400` | `invalid product or version name` |
| `400` | `product name products is reserved` |
| `400` | `version name <version> is reserved` |
| `400` | `invalid file name: use [A-Za-z0-9._-] only` |
| `400` | `<name> is reserved: publishing writes it` |
| `409` | `version <product>/<version> is already published and cannot be changed` |
| `422` | `version <product>/<version> already has <n> staged files (limit <n>)` (replacing a staged file is still allowed) |
| `413` | `file exceeds <bytes> bytes` |
| `413` | `version <product>/<version> would exceed its staging quota of <bytes> bytes` |
| `507` | `upload staging area is full (limit <bytes> bytes): publish or abandon pending versions` |
| `507` | `not enough free disk space on the registry` |
| `422` | `sha256 mismatch: got <actual>, X-Checksum-Sha256 says <expected>` |
| `422` | `registry.yaml: <reason>`, `registry.yaml is larger than 64 KiB` |
| `422` | `CHANGELOG.md is larger than 1 MiB`, `CHANGELOG.md is not UTF-8 text` |
| `422` | `artifacts.json …`: see [Upload rules](../upload-rules.md) |
| `500` | `internal error` (disk error, client disconnected) |

The quotas are described in [Quotas and staging](../../operations/quotas-and-staging.md); every message, with its cause and fix, is in [Errors](../errors.md).

## Large file upload

A large file is sent in parts, several at a time, and resumes after a cut. What it is for is explained in [Publish large files](../../guides/publish-large-files.md). [localrectl](../localrectl.md) does all of this on its own; this section is for writing another client. Every route needs the upload token, except `/capabilities`.

| Step | Method and route |
| --- | --- |
| 0. Does the server support it? | `GET /capabilities` |
| 1. Announce the file | `POST /{product}/artifacts/{version}/uploads` |
| 2. Send each part | `PUT /{product}/artifacts/{version}/uploads/{id}/parts/{n}` |
| (after a cut) See the parts received | `GET /{product}/artifacts/{version}/uploads/{id}` |
| 3. Finish: check and stage the file | `POST /{product}/artifacts/{version}/uploads/{id}/complete` |
| (or) Cancel | `DELETE /{product}/artifacts/{version}/uploads/{id}` |

Then upload `registry.yaml` and publish, as usual.

### 0. Does the server support it?

`GET /capabilities` → `200`

```json
{
  "uploads": {
    "sessions": true,
    "part_size": 67108864,
    "max_parts": 10000,
    "max_file_size": 1099511627776,
    "max_simple_file_size": 209715200
  },
  "downloads": {
    "ranges": true,
    "mode": "proxy"
  }
}
```

| Field | Meaning |
| --- | --- |
| `uploads.sessions` | `true` when large file uploads are possible (the server has an upload token). |
| `uploads.part_size` | Usual size of a part, bytes. |
| `uploads.max_parts` | Most parts for one file: 10 000. |
| `uploads.max_file_size` | Largest file sent in parts, bytes. |
| `uploads.max_simple_file_size` | Largest file sent with `PUT …/files/{name}`, bytes. |
| `downloads.ranges` | Always `true`: files can be downloaded in pieces. |
| `downloads.mode` | `proxy`, or `redirect` when downloads go straight to the bucket. |

An older server answers `404`: send every file with `PUT …/files/{name}`.

### 1. Announce the file

`POST …/uploads` with `{"name": "model.bin", "size": 53687091200}` → `201`

```json
{
  "upload_id": "QX7ZJ2N4WKLT6Y3R5BVHM8DPFA",
  "name": "model.bin",
  "size": 53687091200,
  "part_size": 67108864,
  "parts_count": 800,
  "expires_at": "2026-12-11T09:00:00Z"
}
```

Keep `upload_id`: every next step uses it. Every check that could refuse the file (name, quotas, free space) happens here, before any byte is sent. `expires_at` is when the upload is deleted if nothing more arrives; each part received pushes it back.

### 2. Send each part

`PUT …/uploads/{id}/parts/{n}`, `n` from 1 to `parts_count`, the bytes of the part as the body. Every part is `part_size` bytes, the last one the rest of the file.

| Header | |
| --- | --- |
| `Content-Length` | Required (curl `-T` sends it). |
| `X-Checksum-Sha256` | Required: the sha256 of the part, hex. |

→ `200 {"number": 3, "size": 67108864, "sha256": "…"}`. Parts can be sent in any order and at the same time. A part sent again replaces the previous one.

### After a cut: see the parts received

`GET …/uploads/{id}` → `200`: the same fields as step 1, and `parts`, the parts received (`number`, `size`, `sha256`), absent while none is. Send the others.

### 3. Finish

`POST …/uploads/{id}/complete` with `{"sha256": "<sha256 of the whole file>"}` → `201`, the same answer as `PUT …/files/{name}`:

```json
{
  "name": "model.bin",
  "size": 53687091200,
  "sha256": "…"
}
```

The file is now staged. When this step fails, nothing is lost: send the missing parts, finish again, or cancel.

### Cancel

`DELETE …/uploads/{id}` → `204`. The parts received are deleted.

### Example with curl

One part after the other, to show the steps:

```sh
reg=https://registry.corp.example/ai-models/artifacts/v1.0.0
file=model.bin

# 1. Announce the file.
size=$(wc -c < "$file" | tr -d ' ')
answer=$(auth | curl -fsS -H @- -d "{\"name\":\"$file\",\"size\":$size}" "$reg/uploads")
id=$(echo "$answer" | jq -r .upload_id)
part_size=$(echo "$answer" | jq -r .part_size)
parts=$(echo "$answer" | jq -r .parts_count)

# 2. Send each part with its sha256.
for n in $(seq 1 "$parts"); do
  dd if="$file" of=part.bin bs="$part_size" skip=$((n - 1)) count=1 2>/dev/null
  auth | curl -fsS -H @- -H "X-Checksum-Sha256: $(shasum -a 256 part.bin | cut -d' ' -f1)" \
    -T part.bin "$reg/uploads/$id/parts/$n"
done
rm part.bin

# 3. Finish with the sha256 of the whole file.
auth | curl -fsS -H @- -d "{\"sha256\":\"$(shasum -a 256 "$file" | cut -d' ' -f1)\"}" \
  "$reg/uploads/$id/complete"
```

`auth` is the function of [Authentication](#authentication).

### Errors

The checks of `PUT …/files/{name}` apply too: names, published version, quotas, free space.

| Status | Message | Meaning |
| --- | --- | --- |
| `403`, `401` | See [Authentication](#authentication). | |
| `400` | `invalid JSON body: …` | The body of step 1 or 3 is not valid JSON. |
| `400` | `size must be positive` | Step 1: the size is missing or zero. |
| `413` | `file exceeds <bytes> bytes` | Step 1: the file is larger than `max-chunked-upload-mb`. |
| `422` | `<name> is sent with PUT …/files/<name>` | `registry.yaml`, `CHANGELOG.md`, `artifacts.json` and `metadata.json` are always sent the usual way. |
| `429` | `too many upload sessions in progress` | Too many large uploads at once on the registry: finish or cancel some. |
| `404` | `upload session not found` | Unknown `upload_id`: expired, finished, cancelled, or of another version. Start again at step 1. |
| `400` | `part number must be between 1 and <n>` | Step 2: no such part. |
| `411` | `Content-Length is required: part <n> is <bytes> bytes` | Step 2: send the size of the part. |
| `400` | `part <n> must be <bytes> bytes, not <bytes>` | Step 2: the part has the wrong size. |
| `400` | `X-Checksum-Sha256 is required: the hex sha256 of the part` | Step 2: the sha256 of the part is missing. |
| `422` | `sha256 mismatch for part <n>: got <actual>, X-Checksum-Sha256 says <expected>` | Step 2: the part was damaged on the way. Send it again. |
| `409` | `part <n> is being uploaded` | The same part is already arriving, or step 3 was called while a part arrives. Wait and retry. |
| `409` | `the upload session is being completed` | Step 3 is running: no part and no cancel meanwhile. |
| `400` | `sha256 is required: the hex sha256 of the whole file` | Step 3: the sha256 is missing. |
| `422` | `missing parts: 1, 4, 7` | Step 3: these parts were not received (the first 50, then `and <n> more`). Send them and finish again. |
| `422` | `sha256 mismatch: got <actual>, the client says <expected>` | Step 3: the reassembled file is not the original, a part comes from another file. |

## Publish a version

`POST /{product}/artifacts/{version}/publish`

Checks the staged files of `<product>/<version>`, writes the version's documents, then makes the version visible in one rename. No request body.

| Parameter | In | Description |
| --- | --- | --- |
| `product`, `version` | path | As for the upload. |
| `latest` | query, optional | `true`: also make this version the product's latest. Accepts `true`/`false`, `1`/`0`, `t`/`f`, any case. Default `false`. |
| `Authorization` | header | `Bearer <token>`. |

```sh
auth | curl -fsS -H @- -X POST "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/publish?latest=true"
```

`200 OK`:

```json
{
  "product": "billing-db-migrations",
  "version": "v1.0.0",
  "files": [
    "CHANGELOG.md",
    "billing-db-migrations_1.0.0.tar.gz",
    "checksums.txt",
    "registry.yaml",
    "release.json"
  ],
  "latest": true
}
```

| Field | Content |
| --- | --- |
| `product`, `version` | The published version. |
| `files` | Every file of the published version, sorted, including those the server wrote (`release.json`, `artifacts.goreleaser.json`, a generated `checksums.txt`). |
| `latest` | Whether the version was made latest. |

What is checked, and what happens after, step by step, is in [Upload rules](../upload-rules.md). In short: `registry.yaml` is required; `artifacts.json`, `metadata.json` and the checksums file are optional but checked when present; at least one artifact is needed. When a check fails, nothing is published and staging is kept: fix the file, upload it again and call publish again.

Errors:

| Status | Message |
| --- | --- |
| `403`, `401` | See [Authentication](#authentication). |
| `400` | `invalid product or version name`, `product name products is reserved`, `version name <version> is reserved` |
| `400` | `latest must be true or false` |
| `409` | `version <product>/<version> is already published and cannot be changed` |
| `404` | `nothing uploaded for <product>/<version>` |
| `422` | `several checksums files: <a> and <b>` |
| `422` | `registry.yaml not uploaded: every version needs its product card` |
| `422` | `<checksums>: line <n> is not "<sha256>  <name>"` |
| `422` | `<name> is not listed in <checksums>` |
| `422` | `<name>: sha256 is <actual> but <checksums> says <expected>` |
| `422` | `metadata.json is not valid JSON`, `metadata.json has neither tag nor version` |
| `422` | `metadata.json describes <tag> (version <version>), not <version>` |
| `422` | `artifacts.json …`: see [Upload rules](../upload-rules.md) |
| `422` | `<name> is uploaded but artifacts.json does not list it` |
| `422` | `no artifact to publish: upload at least one file besides registry.yaml` |
| `500` | `internal error`. When it happens after the rename, the version **is** published; the server log says `version published but latest not updated` or `version published but index.json not updated`. |

> [!WARNING]
> A published version is immutable: any later `PUT` or `publish` for it answers `409`. To ship a fix, publish a new version.

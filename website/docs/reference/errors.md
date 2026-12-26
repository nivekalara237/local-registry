---
title: Errors
description: Every error message the server sends, grouped by phase, with its cause and how to fix it.
sidebar_label: Errors
---

Every error of a JSON route is a status code and a body `{"error": "<message>"}`. The messages below are the server's exact strings; `<…>` marks a value filled in. A `500` always says `internal error`: the real cause is in the server log, and in the audit log for upload routes. For symptoms rather than messages, see [Troubleshooting](../troubleshooting.md).

## Authentication

Upload routes only (`PUT …/files/{name}`, `POST …/publish`, and the routes of a large file upload).

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `403` | `upload is disabled: no token configured` | The server runs without a token (`LOCAL_REGISTRY_UPLOAD_TOKEN`, `auth.token.value`, `upload-token`), Basic users nor OAuth2 issuers. | Configure a token on the server and restart it. See [Authentication](../operations/authentication.md#token). |
| `401` | `invalid or missing bearer token` | `auth.type: token` or `oauth2`: no `Authorization` header, another scheme than `Bearer`, a wrong token, or an OAuth2 token refused (expired, wrong audience…). | Send `Authorization: Bearer <token>`. For the upload token, compare `token_id`s with `local-registry config`; for an OAuth2 token, read the `reason` of the `auth_failed` event in the [audit log](../operations/audit-log.md). See [When a token is refused](../operations/authentication.md#when-a-token-is-refused). |
| `401` | `invalid or missing credentials: send Basic or Bearer` | `auth.type: basic`: no `Authorization` header, a wrong user name or password, or a wrong token. The `WWW-Authenticate` headers list the accepted schemes. | Send `curl -u <user>:<password>`, or the token. See [Basic authentication](../operations/authentication.md#basic-authentication). |
| `403` | `permission <name> required` | Valid credentials without the permission the route needs: `publish` to upload or publish, `read` to read with `--anonymous-read=false`. | Grant it: `scopes` of the Basic user, or the `permissions` block of the OAuth2 issuer. See [Permissions](../operations/authentication.md#permissions). |
| `401` | `session expired or unknown: log in again` | A read came with a session cookie that expired, was logged out, or was lost at a restart. The cookie is cleared. | Log in again. See [Login sessions](../operations/security.md#login-sessions). |
| `400` | `sessions need https` | A login (`POST /auth/session`, `/auth/oidc/<name>/login`) over plain http to another host than `localhost`. | Serve over https, or set `X-Forwarded-Proto: https` in the TLS reverse proxy. |
| `403` | `origin <origin> may not log in: add it to cors.allowed-origins` | A login or logout from a page of another origin. | Add the origin of the web interface to `cors.allowed-origins`. |
| `429` | `too many failed logins: retry later` | 5 failed logins within a minute from this address for this user. | Wait the `Retry-After` seconds, and check the password. |
| `403` | `X-CSRF-Token required: a write with the session cookie must send the csrfToken of the login or of /whoami` | A write came with the session cookie, without its anti-CSRF token or with another one. | Send the `csrfToken` of the login or of `GET /whoami` in `X-CSRF-Token`. See [Writes with the cookie](../operations/security.md#writes-with-the-cookie). |
| `403` | `origin <origin> may not write with the session cookie: add it to cors.allowed-origins` | A write with the session cookie from a page of another origin. | Add the origin of the web interface to `cors.allowed-origins`. |
| `401` | `invalid user name or password` | An OIDC self-login refused: wrong password, or an ID token refused. | Check the password; the `reason` of the `session_login_failed` event says why. See [When a login is refused](../operations/authentication.md#when-a-login-is-refused). |
| `404` | `no redirect login for issuer "<name>"`, `no self-login for issuer "<name>"` | No issuer of that name has a `login` block, or this way of logging in is off. | Check `login.redirect` and `login.self-login`, and the names in `GET /capabilities`. |
| `400` | `invalid return_to` | The `return_to` of a redirect login is not a path of the web interface. | Send a path starting with a single `/`. |
| `415` | `send the user name and the password as JSON (Content-Type: application/json)` | An OIDC self-login without a JSON body. | Send `{"username": …, "password": …}` with `Content-Type: application/json`. |
| `404` | `no logout at issuer "<name>"` | A logout at the provider for an issuer without `login` block, whose provider has no `end_session_endpoint` (Dex), or without `public-url` nor `logout-redirect-url`. | Offer the logout only when `GET /capabilities` shows `logout`. See [Log out at the provider](../operations/authentication.md#log-out-at-the-provider). |
| `415` | `submit the logout as a form (Content-Type: application/x-www-form-urlencoded)` | A logout at the provider sent as JSON, or by `fetch`. | Submit a form with `csrf_token` and `return_to`. |
| `502` | `identity provider unavailable: retry later` | The registry cannot reach the provider of an OIDC login. | Check the network between the registry and the provider; the server log holds the cause. |
| `503` | `too many logins in progress: retry later` | 1000 redirect logins started in the last 5 minutes are not finished. | Wait `Retry-After`. Many of them at once may be an attack. |
| `401` | either message above, on a read | The server runs with `--anonymous-read=false`: reads need credentials too, holding the `read` permission. | Send credentials. See [Protect the reads](../operations/security.md#protect-the-reads). |

## Names

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `400` | `invalid product or version name` | A name outside `[A-Za-z0-9._-]`, `.`, `..`, or the version `latest` on an upload route. | Use a valid name: a git tag such as `v1.4.2` is. |
| `400` | `product name products is reserved` | `products` would collide with `GET /products`. | Pick another product name. |
| `400` | `version name <version> is reserved` | `artifacts.json`, `artifacts.goreleaser.json`, `release.json` or `index.json` as a version. | Pick another version name. |
| `400` | `invalid file name: use [A-Za-z0-9._-] only` | A file name with spaces, `/`, or other characters. | Rename the file. |
| `400` | `<name> is reserved: publishing writes it` | Upload of `artifacts.goreleaser.json`, `release.json` or `index.json`. | Do not send it: the server writes it. |
| `400` | `latest must be true or false` | `publish?latest=` with another value. | Use `true` or `false`. |
| `404` | `not found` | On read routes, an invalid name gives `404`. | Check the name. |

## State of the version

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `409` | `version <product>/<version> is already published and cannot be changed` | A published version is immutable. | Publish a new version. |
| `404` | `nothing uploaded for <product>/<version>` | Publish called before any upload, or after the staging purge. | Upload the files, then publish. |

## Quotas and disk

Raised while uploading. See [Quotas and staging](../operations/quotas-and-staging.md).

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `413` | `file exceeds <bytes> bytes` | A file over `--max-upload-mb`. | Raise the limit, or split the file. |
| `413` | `version <product>/<version> would exceed its staging quota of <bytes> bytes` | The version's staged files would exceed `--max-version-mb`. | Raise the limit, or publish fewer files. |
| `422` | `version <product>/<version> already has <n> staged files (limit <n>)` | More files than `--max-version-files`. Replacing a staged file is still allowed. | Raise the limit, or archive files together. |
| `507` | `upload staging area is full (limit <bytes> bytes): publish or abandon pending versions` | All staged versions together exceed `--max-staging-mb`. | Publish pending versions, delete abandoned ones, or raise the limit. |
| `507` | `not enough free disk space on the registry` | The upload would leave less than `--min-free-mb` free. | Free disk space or grow the volume. |

## File content

Raised when the file is uploaded.

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `422` | `sha256 mismatch: got <actual>, X-Checksum-Sha256 says <expected>` | The bytes received are not the ones announced: corrupted transfer, or wrong file. | Send the file again; check the local file. |
| `422` | `registry.yaml: <reason>`, `registry.yaml is larger than 64 KiB` | Invalid product card. | Fix the file: every reason is listed in [registry.yaml](./registry-yaml.md). |
| `422` | `CHANGELOG.md is larger than 1 MiB` | Release notes too large. | Keep only recent versions, or the section of this version. |
| `422` | `CHANGELOG.md is not UTF-8 text` | A binary file, or another encoding. | Save it as UTF-8. |

### artifacts.json

Raised when `artifacts.json` is uploaded, and again at publish. See [Upload rules](./upload-rules.md).

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `422` | `artifacts.json is larger than 32 MiB` | Too large. | — |
| `422` | `artifacts.json is not a JSON array of objects` | Not GoReleaser's format. | Send `dist/artifacts.json` as GoReleaser wrote it. |
| `422` | `artifacts.json: entry <i> is null` | A `null` in the array. | Remove it. |
| `422` | `artifacts.json: name, path and type must be strings: <reason>` | A field of the wrong type. | Fix the entry. |
| `422` | `artifacts.json: a <type> entry has no name` | A published entry without `name`. | Fix the entry. |
| `422` | `artifacts.json lists <name> twice` | Two published files with one name. | Rename them in `.goreleaser.yaml`. |
| `422` | `artifacts.json lists "<name>", a name that cannot be uploaded` | An invalid or reserved name. | Rename the file. |
| `422` | `artifacts.json references <name>, which is not uploaded: upload every file first, artifacts.json last` | `artifacts.json` sent before a file it lists, or that file is missing. | Upload the file, then `artifacts.json` again. |
| `422` | `<name>: sha256 is <actual> but artifacts.json says <expected>` | The staged file is not the one GoReleaser built. | Upload the right file. |

## Publish

Raised by `POST …/publish`, in this order. Nothing is published; staging is kept.

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `422` | `several checksums files: <a> and <b>` | Two files ending in `checksums.txt`. | Keep one. |
| `422` | `registry.yaml not uploaded: every version needs its product card` | No product card. | Upload `registry.yaml`, then publish again. |
| `422` | `<checksums>: line <n> is not "<sha256>  <name>"` | A malformed line in the checksums file. | Send the file GoReleaser or `sha256sum` wrote. |
| `422` | `<name> is not listed in <checksums>` | A staged file that the checksums file does not cover. | Add it to the checksums, or do not upload it; or send no checksums file and let publish write one. |
| `422` | `<name>: sha256 is <actual> but <checksums> says <expected>` | The staged file differs from the checksums. | Upload the right file. |
| `422` | `metadata.json is not valid JSON` | Corrupted `metadata.json`. | Send GoReleaser's file, or none. |
| `422` | `metadata.json has neither tag nor version` | Not GoReleaser's `metadata.json`. | Send GoReleaser's file, or none. |
| `422` | `metadata.json describes <tag> (version <v>), not <version>` | `metadata.json` of another build. | Publish under the version GoReleaser built, or send the right file. |
| `422` | `<name> is uploaded but artifacts.json does not list it` | With `artifacts.json`, a staged file it does not publish. | Remove the cause: list the file (`release.extra_files`) or do not upload it. |
| `422` | `no artifact to publish: upload at least one file besides registry.yaml` | Only the card, notes, metadata, checksums or attachments were staged. | Upload the files of the release. |
| `500` | `internal error` | Disk or permission error. When the server log says `version published but latest not updated` or `version published but index.json not updated`, the version **is** published. | Read the server log; see [Upload rules](./upload-rules.md). |

## Large file upload

Raised by the routes of a [large file upload](../guides/publish-large-files.md) (`…/uploads`). The checks of the names, of the published version and of the quotas above apply too. When finishing fails, nothing is lost: the pieces received are kept.

| Status | Message | Cause | Fix |
| --- | --- | --- | --- |
| `400` | `invalid JSON body: …` | The body of the announce or of the finish is not valid JSON. | Send `{"name": …, "size": …}` or `{"sha256": …}`. |
| `400` | `size must be positive` | The announced size is missing or zero. | Send the size of the file, in bytes. |
| `413` | `file exceeds <bytes> bytes` | The file is larger than `max-chunked-upload-mb`. | Raise `max-chunked-upload-mb`. |
| `422` | `<name> is sent with PUT …/files/<name>` | `registry.yaml`, `CHANGELOG.md`, `artifacts.json` and `metadata.json` cannot be sent in pieces. | Send them with `PUT …/files/{name}`. |
| `429` | `too many upload sessions in progress` | `max-upload-sessions` large uploads are running. | Finish or cancel some, or raise `max-upload-sessions`. |
| `404` | `upload session not found` | The upload expired (`upload-session-ttl`), was finished or cancelled, or belongs to another version. | Start the upload again. |
| `400` | `part number must be between 1 and <n>` | No such piece. | Send pieces 1 to `parts_count`. |
| `411` | `Content-Length is required: part <n> is <bytes> bytes` | The piece was sent without its size. | Send a `Content-Length` (curl `-T` does). |
| `400` | `part <n> must be <bytes> bytes, not <bytes>` | The piece has the wrong size. | Cut the file in pieces of `part_size` bytes. |
| `400` | `X-Checksum-Sha256 is required: the hex sha256 of the part` | The sha256 of the piece is missing. | Send it in `X-Checksum-Sha256`. |
| `422` | `sha256 mismatch for part <n>: got <actual>, X-Checksum-Sha256 says <expected>` | The piece was damaged on the way. | Send it again. |
| `409` | `part <n> is being uploaded` | The same piece is already arriving, or finishing was asked while a piece arrives. | Wait, then retry. |
| `409` | `the upload session is being completed` | The upload is being finished. | Wait for the answer of the finish. |
| `400` | `sha256 is required: the hex sha256 of the whole file` | The sha256 of the file is missing. | Send `{"sha256": …}`. |
| `422` | `missing parts: <numbers>` | Some pieces did not arrive (the first 50, then `and <n> more`). | Send them, then finish again. |
| `422` | `sha256 mismatch: got <actual>, the client says <expected>` | The reassembled file is not the original: a piece comes from another file. | Send the wrong pieces again, or cancel and start again. |

## Read routes

| Status | Message | Cause |
| --- | --- | --- |
| `404` | `not found` | Unknown product or version, no latest version, a version without the requested file (`artifacts.json`, `metadata.json`, `release.json`), or an invalid name. |
| `404` | `404 page not found` (plain text) | Unknown path. |
| `404` | `404 page not found` (plain text) | On download routes: file missing, staged, hidden, outside the public trees, or `latest` used as the version. |
| `405` | `Method Not Allowed` (plain text) | Wrong method, such as `GET /releases/…`. The `Allow` header gives the right one. |
| `400` | `unknown parameter "<name>": use q, keyword, …` | `GET /products/search` with a parameter it does not know, often a typo. | Use the parameters of [Search products](./api/products.md#search-products). |
| `400` | `limit must be between 1 and 100`, `sort must be one of …`, `… must be true or false`, `label "<label>" must be key=value, …`, `updatedSince must be a date: YYYY-MM-DD` | `GET /products/search` with invalid values; one message lists them all, separated by `;`. | Fix each value. |
| `400` | `invalid cursor` | A `cursor` that the server did not write, or truncated. | Send the `next` value as is, URL-encoded. |
| `400` | `cursor does not match the query: keep the same filters and sort` | A cursor sent with other criteria or another `sort` than the page it comes from. | Keep the criteria and `sort` of the first page; only `limit` may change. |
| `500` | `<product>/<version>/release.json is not valid JSON` | A `release.json` damaged on disk. |
| `500` | `internal error` | Unreadable disk, or a stored `artifacts.json` or `metadata.json` that is not valid JSON. |

## Server startup

Startup errors are written to stderr as `Error: <message>`, and the process exits with code `2` (configuration) or `1` (runtime). They are listed in [Command line](./cli.md).

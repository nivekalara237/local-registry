---
title: Guarantees and limitations
sidebar_label: Limitations
description: What Local Registry guarantees, how, and the limits you should know before you depend on it.
---

This page describes what the registry guarantees and the limits to consider before using it.

## Guarantees

| Guarantee | How |
| --- | --- |
| A file being received is never visible. | It is written to `bin.local/.uploads-tmp/`, then renamed into staging once complete and checked. |
| A version appears complete, or not at all. | Publish renames the whole staging directory into the public tree in one operation. |
| Published files match their checksums. | Before publishing, every file is checked against the uploaded checksums file. Without one, publish computes the sha256 of every file and writes `checksums.txt`. |
| Download URLs in `artifacts.json` point to the version's own files. | They are rewritten in staging, after each listed file was checked, before the version becomes visible. |
| The latest version changes in one step. | The new `<product>/release.json` is written beside the old one, then renamed over it. |
| A published version never changes through the API. | Upload and publish of an existing version answer `409`. |
| Parallel uploads cannot exceed a quota together. | Quotas are checked again under the upload lock. |
| Every publication is traceable. | The audit log records it, with the sha256 of each file and the `token_id`, before the client gets its answer. |

These guarantees hold under two conditions:

- `bin.local/` is on **one file system**, because renames are atomic only within one;
- **one server** writes to a given asset path, because the upload lock lives in the process.

## Limitations

### Access control

- **Signed downloads (`storage-downloads: redirect`) need clients that follow redirects (`curl -L`) and reach the bucket.** A signed URL may show in the logs of a proxy until it expires.
- **Reads are public by default.** Everything under `bin.local/assets/` and `assets/` can be downloaded without authentication, unless the server runs with `--anonymous-read=false`. See [Protect the reads](operations/security.md#protect-the-reads).
- **One upload token per server.** Every holder of the upload token shares it, and it holds every permission. Use [Basic users or OAuth2 tokens](operations/authentication.md) to tell publishers apart.
- **Permissions apply to the whole registry.** `read` and `publish` cannot be limited to one product yet.
- **No LDAP yet.** Passwords are checked by Basic users, or by an identity provider with the [OIDC login](operations/authentication.md#oidc).
- **The OIDC login keeps the roles of the login.** A role removed at the provider takes effect at the next login. The logout of the registry does not end the session at the provider; the [logout at the provider](operations/authentication.md#log-out-at-the-provider) does, when the provider offers it (not Dex).
- **A revoked OAuth2 token stays valid until it expires**: the server checks tokens locally, without asking the provider.
- **Without TLS, the token travels in clear text.** Run HTTPS in the server or in a proxy. See [Security](operations/security.md).
- **`X-Forwarded-For` is recorded, not verified.**

### Availability and scale

- **One instance per asset path.** There is no clustering or replication. High availability means a fast restart on the same volume, and backups.
- **No cache on disk.** With `storage-type: disk`, each request reads the disk: product and index routes scan the version directories of a product at each call. With a bucket, the product list and the indexes are kept in memory for `storage-cache-ttl` (5 minutes by default) and emptied at each publication; a change made to the bucket by hand shows only after that delay, or after a restart. Files themselves are never cached. See [Settings](reference/cli.md#settings).
- **No metrics endpoint.** Monitor through `/healthz`, the request logs and the audit log. See [Monitoring](operations/monitoring.md).

### Content

- **No delete route**, for staging or published versions. Removing a version is a manual operation on disk. See [Storage and backup](operations/storage-and-backup.md).
- **Files above 200 MiB** are sent as a large file upload, up to 1 TiB: localrectl does it on its own. See [Publish large files](guides/publish-large-files.md).
- **Flat files only.** A version holds files, not directories: archive a directory before you publish it.
- **Without `artifacts.json`, `os` and `arch` are unknown.** The server infers the kind of each file from its name only. Upload an `artifacts.json`, hand-written if needed, when consumers need the platform. See [Publish plain files](guides/publish-plain-files.md).
- **Versions published before the `local-registry/v1` standard** have no `release.json`. They are not listed by `/products` and `/<product>/index`, and cannot be the latest.
- **The audit log is not signed**, and a failed audit write does not fail the request.
- **Symbolic links** are checked on the file download routes only. Catalogue and upload routes follow links found on disk: keep links out of the asset path.
- **Configuration and TLS certificates are read at startup.** A change needs a restart.

### Deprecated

- `POST /releases/{version}` reads the `gitlab` product only and is deprecated. Use `POST /releases/{product}/{version}`. See [Legacy routes](reference/api/legacy.md).
- `/artifacts/all` returns the raw content of every `artifacts.json`, `metadata.json` and checksums file. It is a low-level view, for clients that read these files directly; other clients should use [the product routes](reference/api/products.md).

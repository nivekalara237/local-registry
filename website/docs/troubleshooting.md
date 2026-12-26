---
title: Troubleshooting
description: Symptoms, causes and fixes for the problems met when running Local Registry and publishing to it.
---

First, find the problem you encountered in the sections below. In each table, look for the displayed message, then read the cause and suggested correction.

For a message grouped by route, see the [error reference](reference/errors.md).

> [!TIP]
> Two commands answer most questions. `local-registry config` shows every setting and where it comes from. The server's standard error shows the exact cause of every failed request, on a `WARN` or `ERROR` line.

## The server does not start

| Symptom | Cause | Fix |
| --- | --- | --- |
| `Error: asset-path is required (…)`, exit `2` | No asset path configured. The server never uses the working directory by default. | Set `--asset-path`, `LOCAL_REGISTRY_ASSET_PATH` or `asset-path`. |
| `Error: asset-path <dir> is not an existing directory` | The directory does not exist, or is a file. | Create it, owned by the service user. |
| `Error: config file <file>: unknown setting "…"` | A typo or a nested key in the configuration file. | Fix the key. The names are the flag names. |
| `Error: unknown flag: --port` | The flag was given before the command. | Put flags after `serve`: `local-registry serve --port 9000`. |
| `Error: unexpected argument "false"` | A boolean flag written with a space. | Write `--disable-generate-token=false`. |
| `bind: address already in use`, exit `1` | Another process listens on the port. | Find it with `lsof -i :8077`, or change `--port`. |
| `Error: loading TLS certificate: …`, exit `1` | A missing file, or a key that does not match the certificate. | Check both paths, and that the key belongs to the certificate. |
| `Error: … staging-ttl must be 0 or at least 1h0m0s` | The TTL is too short for a 30-minute upload. | Use `0` or at least `1h`. |
| A setting has an unexpected value | A forgotten `LOCAL_REGISTRY_*` variable wins over the file. In a container, the image sets the asset path, address and port. | Run `local-registry config`: the `SOURCE` column shows where each value comes from. |

## Authentication

| Symptom | Cause | Fix |
| --- | --- | --- |
| `403 upload is disabled: no token configured` | The server has no upload token. Startup printed `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled`. | Set `LOCAL_REGISTRY_UPLOAD_TOKEN` or `auth.token.value` for the server, then restart. Check with `local-registry config`. |
| `401 invalid or missing bearer token` | Wrong token, wrong header, or a token changed without a restart. With `auth.type: oauth2`, an OAuth2 token refused. | Send exactly `Authorization: Bearer <token>`, with no extra space or newline. Compare `token_id` values: see [Token](operations/authentication.md#token). For an OAuth2 token, the `reason` field of `auth_failed` in the audit log says why: see [When a token is refused](operations/authentication.md#when-a-token-is-refused). |
| `401 invalid or missing credentials: send Basic or Bearer` | `auth.type: basic`: wrong user name or password. Or the stored password is the base64 of another text, often of the password with a newline (`echo` instead of `printf`). | Re-encode the password with `printf '%s' 'the-password' \| base64` and restart. |
| `401` on a read (`GET`) | The server runs with `--anonymous-read=false`. | Send credentials. `/healthz`, `/livez`, `/capabilities` and `/registry/json-schema` stay public. |
| `403 permission publish required` (or `read`) | The credentials are valid, but lack that permission. A Basic user without `scopes`, or an OAuth2 token without a matching role, may only read. | Add the permission to the user's `scopes`, or to the issuer's `permissions` block, and restart. `/whoami` shows the permissions granted. See [Permissions](operations/authentication.md#permissions). |
| An OAuth2 token gets `401`, `audit.log` says `audience mismatch` | The token was made for another application. | Set `audience` to the token's `aud`; with Keycloak, add an *Audience* mapper. See [Keycloak](operations/authentication.md#keycloak). |
| `oauth2: cannot fetch the keys of an issuer` in the log | The server cannot reach the identity provider, or the discovery document names another issuer. | Check the URL from the server's host, and that `issuer` matches the provider's `issuer` exactly. Its tokens are refused until it answers; the server retries every minute. |
| `WARN upload token generation skipped …` | `--disable-generate-token=false` while a token is configured. The configured one stays in use. | Expected. Drop the flag, or unset the configured token to get a generated one. |
| `curl: (60) SSL certificate problem` | Self-signed or private certificate authority. | `curl --cacert ca.pem`; for `localrectl`, `--server-ca-file ca.pem` or `LOCAL_REGISTRY_CA_FILE=ca.pem`. |
| `400 Client sent an HTTP request to an HTTPS server.` | Plain HTTP to a server running TLS. | Use `https://`. |
| The web interface comes back with `login_error=expired` after the login page | The browser did not keep the cookie of the login: Safari refuses `Secure` cookies on `http://localhost`, or the login took more than 5 minutes. | Use Chrome or Firefox for a local test, or https; log in again. See [OIDC](operations/authentication.md#oidc). |
| The logout at the provider stops on an error page of the provider | The return address of the logout is not registered as is at the provider (Keycloak: *Valid post logout redirect URIs*). | Register `logout-redirect-url`, as `local-registry config` shows it (`logout callback …`). See [Log out at the provider](operations/authentication.md#log-out-at-the-provider). |
| The logout at the provider answers `403` | The page of the web interface sent `Origin: null` (it uses `Referrer-Policy: no-referrer`), or its origin is not in `cors.allowed-origins`. | Use another referrer policy on the page that submits the logout form, or add its origin. |
| Logged in with OIDC, but only allowed to read | The provider did not put the roles in the ID token. | For Keycloak, add a *User Realm Role* mapper with *Add to ID token*; check `roles` with `/whoami`. See [Keycloak login](operations/authentication.md#keycloak-login). |

## Upload and publish

| Symptom | Cause | Fix |
| --- | --- | --- |
| `422 registry.yaml not uploaded: every version needs its product card` | No product card in staging. | Add a `registry.yaml` (see [Write registry.yaml](guides/write-registry-yaml.md)), or pass `--product-file` to `localrectl`. Then publish again: the rest of the staging is kept. |
| `422 no artifact to publish: upload at least one file besides registry.yaml` | Staging holds only documents: `registry.yaml`, `metadata.json`, `CHANGELOG.md`, checksums. | Upload the files you deliver themselves. |
| `422 artifacts.json references <name>, which is not uploaded` | `artifacts.json` was sent before a file it lists. | Send that file, then `artifacts.json` again. |
| `422 <name> is uploaded but artifacts.json does not list it` | An extra file in staging: an earlier attempt, a raw build binary. | Remove the staging (`bin.local/.uploads/<product>/<version>`) and upload again. |
| `422 <name> is not listed in <checksums>` | A file the checksums file does not cover. | Do not send it, have your build checksum it, or send no checksums file: publish then writes one. |
| `422 <name>: sha256 is … but … says …` | The file changed after its checksum was computed, or the wrong file was sent. | Send the right file. |
| `422 metadata.json describes …, not …` | The version in the URL is not the tag in `metadata.json`. | Publish under the tag. The scripts read it from `metadata.json`. |
| `422 several checksums files: a and b` | Two files whose names end with `checksums.txt`. | Keep one. |
| `409 version … is already published and cannot be changed` | Published versions are immutable. | Publish a new version number. See [Products and versions](concepts/products-and-versions.md). |
| `400 version name release.json is reserved` (or `index.json`, `artifacts.json`, `artifacts.goreleaser.json`) | These names are files of the product directory. | Choose another version name. |
| `413 file exceeds … bytes` | One file is larger than `max-upload-mb`. | Raise `max-upload-mb`, or send the file as a [large file upload](guides/publish-large-files.md): localrectl does it on its own from 100 MiB. See [Quotas and staging](operations/quotas-and-staging.md). |
| `404 upload session not found` | The large file upload no longer exists: it was interrupted for longer than `upload-session-ttl` (24 hours by default), finished, or cancelled. | Start the upload again. With localrectl, run the same command. |
| `422 missing parts: …` | Some pieces of a large file did not arrive. | With localrectl, run the same command again. Otherwise send the missing pieces, then finish again. |
| `429 too many upload sessions in progress` | Too many large files are being sent at the same time. | Wait for some to finish, or ask the administrator to raise `max-upload-sessions`. |
| `413 … would exceed its staging quota` / `422 … staged files (limit …)` | The version is larger than `max-version-mb`, or has more files than `max-version-files`. | Raise the quota, or remove files from staging. |
| `507 upload staging area is full …` | Too many unpublished uploads, all versions together. | Publish or abandon pending versions, or raise `max-staging-mb`. |
| `507 not enough free disk space on the registry` | The upload would leave less than `min-free-mb` free. | Free disk space or grow the volume. |
| Upload cut through a reverse proxy (`413` or `504` from the proxy) | The proxy limits the body size or the duration. | Raise the proxy's body size limit and timeouts. See [Security](operations/security.md). |
| Downloaded file starts with `--------------------------` | The file was uploaded with `curl -F` (multipart). | Upload with `curl -T file`. |

## localrectl

| Symptom | Cause | Fix |
| --- | --- | --- |
| `already published` | The version is already published: a version never changes. | Publish a new version. In a CI job that may run twice, add `--if-exists skip`. |
| The directory to publish holds a subdirectory | The registry stores flat files. | Archive the subdirectory, for example `tar czf name.tar.gz -C dir name`, or add `--compress-subdirs` (or `--skip-subdirs`). See [Publish plain files](guides/publish-plain-files.md). |
| `--product-file` or `--version` is missing | Both are required, except `--version` for a GoReleaser build whose `metadata.json` gives the version. | Add the missing option. |
| TLS error against a registry with a private certificate | `localrectl` does not trust the private CA that signed the certificate. | Pass the CA certificate with `--server-ca-file` or `LOCAL_REGISTRY_CA_FILE`. |
| Exit code `2` | Wrong use of the command: unknown flag, missing argument, wrong setting. | Check the command with `--help`, and the settings in use with `localrectl config`. |

## Reads and downloads

| Symptom | Cause | Fix |
| --- | --- | --- |
| `404` on `/<product>/releases/latest` | No version of this product was published with `latest=true`, or `<product>/release.json` names a version that is not published. | Publish with `--latest`, or see [Change the latest version](guides/change-latest.md). |
| `404` on `/<product>/artifacts` or `/<product>/artifacts/<version>` | The version was published without `artifacts.json` (plain files). | Read `/<product>/releases/<version>` instead: it exists for every version. |
| `404` on `/artifacts/metadatas/<product>` | No latest version, or a version published without `metadata.json`. | Read `/<product>/releases/<version>`. |
| `404` on `POST /releases/v1.2.3` | This deprecated route reads the `gitlab` product only. | Use `/releases/<product>/v1.2.3`. |
| `404` on `/assets/binary/…` | The path must be relative to the asset path and every `/` encoded as `%2F`. Staging, hidden files and links leaving the version are never served. | Use the URLs given in `release.json` instead. |
| Relative `path` or `url` values | `public-url` is not set. | Set it. It applies to versions published afterwards. See [Configuration](operations/configuration.md). |
| A version or a product is missing from `/products` or `/<product>/index` | The version has no `release.json`: it was published before the `local-registry/v1` standard. | Publish it again under a new version number. |
| A bucket is slow, or an upload or download seems stuck | Unknown without details. | Start the server with `--debug`: each storage operation, the S3 parts and the progress of each transfer are written on standard error. See [Monitoring](operations/monitoring.md#debug-output). |
| A download answers `302` and an empty body | `storage-downloads: redirect`: the file is downloaded from the bucket. | Follow the redirect: `curl -L`. |
| The signed URL answers `403` (`SignatureDoesNotMatch`, `Request has expired`) | The clock of the server is wrong, the URL expired, or the session of temporary credentials ended. | Synchronise the clock (NTP); raise `storage-signed-url-ttl`; request the file from the server again. |
| The signed URL cannot be reached | Clients reach the bucket at another address than the server. | Set `storage-s3-public-endpoint`. |
| Download cut | No data could be sent for 20 seconds (stalled client or storage). | Resume with `curl -C -`. See [Monitoring](operations/monitoring.md). |
| Unexpected `301` | `..` or `//` in the URL. | Clean the URL. |

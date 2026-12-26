---
title: Changelog
description: Changes of local-registry that affect operators, publishers and clients.
---

This page lists the changes of local-registry that matter to the people who run it, publish to it, or read from it. Versions follow [semantic versioning](https://semver.org). Before `1.0.0`, pre-releases may still change behaviour.

## Unreleased

### Added

- **Basic authentication**: `auth.type: basic` lets users with a password publish, next to the upload token. Passwords are stored encoded in base64 (not hashed), inline in the configuration file or in a CSV, JSON or YAML users file, with `${VAR}` expanded. See [Basic authentication](operations/authentication.md#basic-authentication).
- **The `auth` section** of the configuration file: `auth.type`, `auth.token.value`, `auth.basic.*`, `auth.oauth2.*`. The `oidc` and `ldap` sections are accepted but not read. See [Authentication](reference/cli.md#authentication).
- **`--anonymous-read=false`**: every read needs credentials, except `/healthz`, `/livez`, `/capabilities` and `/registry/json-schema`. Reads stay public by default. See [Protect the reads](operations/security.md#protect-the-reads).
- **`GET /livez`**: the liveness probe under its Kubernetes name, same answer as `/healthz`.
- **CORS**: a page of an allowed origin may send `Authorization` on reads, and read `WWW-Authenticate`. It still cannot upload.
- **Login sessions** (`auth.session.enable`, off by default): the web interface logs in once on `POST /auth/session` and reads with an `HttpOnly` cookie; `DELETE /auth/session` logs out. Sessions are kept in memory. `GET /capabilities` gains `auth.schemes` and `auth.session`. See [Login sessions](operations/security.md#login-sessions).
- **The OIDC login** (`auth.type: oidc`): people log in to the web interface with their identity provider, by redirect to its login page (authorization code with PKCE), or with the form of the interface (`login.self-login`, off by default). Configured with a `login` block on an issuer of `auth.oauth2.issuers`; the tokens of the issuers and the upload token keep working. New routes `/auth/oidc/{name}/login` and `/auth/oidc/{name}/callback`; `GET /capabilities` gains `auth.oidc`. See [OIDC](operations/authentication.md#oidc).
- **Logout at the OIDC provider** (OpenID Connect RP-Initiated Logout): `POST /auth/oidc/{name}/logout` ends the session of the registry and of the provider, when the provider has an `end_session_endpoint` (Keycloak, Casdoor; not Dex). The ID token of the login, kept in the session on the server, is posted to the provider so that it does not ask to confirm. New key `login.logout-redirect-url`, route `/auth/oidc/{name}/logout/callback`, and `logout` in `auth.oidc` of `GET /capabilities`. `DELETE /auth/session` is unchanged. See [Log out at the provider](operations/authentication.md#log-out-at-the-provider).
- **`publishedBy` in `index.json`**: each entry of `versions` gives who published it, so a client can find the versions of a person without reading every `release.json`. An `index.json` written before keeps an empty `publishedBy` until the next publish of its product. `release.json` and the entries of `index.json` also gain `lastUpdatedBy`, `deletedAt` and `deletedBy`, reserved and always `null` for now. See [index.json](reference/index-json.md).
- **`GET /releases/search?publishedBy=`**: the versions one caller published, across all products, newest first, paginated like `/products/search`. Read from the `index.json` files, public like the other reads. See [Search releases by publisher](reference/api/products.md#search-releases-by-publisher).
- **Writes with the session cookie**: a browser logged in may upload and publish with its cookie, with the anti-CSRF token of its session in `X-CSRF-Token` (`csrfToken` of the login and of `/whoami`). Without it: `403` and a `csrf_refused` audit event. The allowed origins may write from a browser with the cookie, never with `Authorization`. See [Writes with the cookie](operations/security.md#writes-with-the-cookie).
- **`GET /whoami`**: the authenticated caller (`method`, `name`, `subject`), always behind credentials and without effect; clients check credentials with it. `whoami` is a reserved product name. See [Who am I](reference/api/index.md#who-am-i).
- **OAuth2 tokens** (`auth.type: oauth2`, alias `jwt`): the server accepts the JWTs of the identity providers and CI you trust (Keycloak, Casdoor, Dex, GitLab CI, GitHub Actions…), listed in `auth.oauth2.issuers`. It checks the signature with the provider's public keys (found by discovery, a JWKS URL or a PEM file), the issuer, the audience and the expiry, locally. Asymmetric algorithms only. A provider out of reach does not stop the server. See [OAuth2](operations/authentication.md#oauth2).
- **Permissions are enforced**: `read`, `publish`, `delete` and `update-product`. Uploading and publishing need `publish`; reading with `--anonymous-read=false` needs `read`. A caller without the permission gets `403 permission <name> required` and a `permission_denied` audit event. The upload token holds all of them. See [Permissions](operations/authentication.md#permissions).
- **The audit log says why an OAuth2 token was refused** (`reason`), while the client gets a generic `401`.
- **`scripts/upload.sh --jwt-token T` and `--basic USER:PASSWORD`** publish with an OAuth2 token or a Basic user instead of the upload token.
- **A new [Authentication](operations/authentication.md) page** gathers every method, with ready-to-use configurations.

### Changed

- **`auth.token.value` is the recommended place of the upload token.** `upload-token` still works as a shortcut, but may be deprecated; both in the same file stop the server. `LOCAL_REGISTRY_UPLOAD_TOKEN` is unchanged and wins over the file.
- **The `Bearer` scheme is case-insensitive**: `bearer <token>` is accepted.
- **`publishedBy` and the audit log name the caller**: the `token_id` of the upload token as before, `basic:<user name>` for a user, or `oauth2:<issuer>:<sub>` for an OAuth2 token (audit fields `principal` and `email`).
- **A Basic user without `scopes` may only read.** Add `scopes: [read, publish]` to the users who publish. An unknown permission in `scopes` stops the server.
- **`GET /whoami` returns the permissions granted** in `scopes`, for every method, the upload token included.

## 1.4.1

### Added

- **`GET /products/search`**: search the products by text, keyword, label, owner, license, deprecation, pre-release and update date, sorted by name, display name or update date, with cursor pagination (`limit`, `next`, and a `Link` header). See [Search products](reference/api/products.md#search-products).
- **`ReadIndex`** in the Go library: the index as `GET /{product}/index` serves it.
- **Large file upload**: files of up to 1 TiB, sent in pieces, several at a time, resumed after a network cut. localrectl uses it on its own. `GET /capabilities` tells clients what the server supports. New settings `max-chunked-upload-mb`, `max-upload-sessions`, `upload-session-ttl`, `upload-part-mb`. See [Publish large files](guides/publish-large-files.md).
- `capabilities` is a reserved product name.
- **Web interface**: a build with the web interface, `local-registry-ui` (binary and archive) and the image tags `X.Y.Z-ui`, serves the web interface on port `3000` next to the API on `8077`. The server-only build is unchanged. Settings `ui.*` in the configuration file, including `ui.base-path` to serve it under a path, and `--disable-ui`. See [Web interface](operations/web-interface.md).
- **CORS**: `cors.allowed-origins` lets web pages of these origins read the API (`GET`, `HEAD`, without cookies). The `-ui` build allows its own interface by default.

### Changed

- **`/healthz` is quiet**: a successful probe is logged at the debug level only, so Kubernetes probes no longer flood the logs.
- **The read routes serve `index.json`.** `GET /products`, `GET /products/search` and `GET /{product}/index` read `<product>/index.json` instead of every `release.json`, about five times faster for a product of 50 versions. They still rebuild the index when the file is missing or no longer matches the disk, so a version removed or a latest changed by hand shows at once.

## 1.0.0-rc.3

### Added

- **The `local-registry/v1` standard.** Every published version now has a `release.json` that describes it: product, version, tag, commit, release notes, and each file with its kind, format, platform, size, sha256 and download URL. Each product has an `index.json` with its card and all its versions. See [The local-registry/v1 standard](concepts/standard-v1.md).
- **Product routes:** `GET /products`, `GET /{product}/index` and `GET /{product}/releases/{version}` (`latest` allowed). See [Product routes](reference/api/products.md).
- **The product card, `registry.yaml`**, uploaded with each version: display name, description, owners, links, keywords, labels, install instructions, deprecation. A JSON schema ships in `schema/registry.schema.json`. See [Write registry.yaml](guides/write-registry-yaml.md).
- **Release notes from `CHANGELOG.md`**: goreleaser's changelog (Conventional Commits) or a Keep a Changelog file. With version headings, only the section of the published version is read. See [Write a changelog](guides/write-changelog.md).
- **Publishing without goreleaser.** `metadata.json`, `artifacts.json` and the checksums file are now optional. Without a checksums file, publish writes `checksums.txt`. Without `artifacts.json`, the kind of each file is inferred from its name. See [Publish plain files](guides/publish-plain-files.md).
- **`upload.sh` publishes a directory**: `upload.sh --version v1.0.0 <product> <dir>` sends every file of the directory, with its sha256, and the product card.
- **Signatures**: `*.sigstore.json` files no longer need a line in the checksums file.

### Changed

- **`registry.yaml` is required** for every publish. Without it, publish answers `422 registry.yaml not uploaded`.
- **"Version group" is now "product"**, everywhere. The publish response field `vcs` is now `product`, and so is the field of the audit log. **Update clients that read the `vcs` field.** URLs do not change.
- **The latest version is designated by `<product>/release.json`**, a copy of the latest version's `release.json`. `<product>/artifacts.json` is still written when the latest version has one, and removed otherwise. The `409 latest … is ambiguous` error no longer exists. Versions published before this change cannot be the latest: publish again. See [Latest](concepts/latest.md).
- **Reserved names**: the product `products`, the versions `release.json`, `index.json`, `artifacts.json` and `artifacts.goreleaser.json`, and uploads named `release.json` or `index.json` are refused with `400`.
- **`upload.sh` on Windows**: the CRs that a native `jq.exe` adds are removed, which fixes `400 Bad Request` on Git Bash, MSYS2 and Cygwin.
- **`upload.sh --root DIR` without a file** reads `DIR/dist/artifacts.json`, else publishes `DIR` itself, instead of the `dist/artifacts.json` of the current directory.

### Removed

- The `--require-product-file` flag, its `LOCAL_REGISTRY_REQUIRE_PRODUCT_FILE` variable and its `require-product-file` key: the product card is always required now. Remove the setting from your configuration file, or the server refuses to start (`unknown setting`).

### Deprecated

- `POST /releases/{version}`: it reads the `gitlab` product only. Use `POST /releases/{product}/{version}`.

### Security

- **Go 1.27.3.** Binaries and images are built with Go 1.27.3, which fixes [GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809).
- **The checksums file of each release is signed** (Sigstore keyless). Verify it with the `cosign verify-blob` command of the release notes.

## 1.0.0-rc.2

- Fixes the name of an environment variable of the release pipeline. No change to the server.

## 1.0.0-rc.1

First pre-release.

- Read routes: the catalogue, `artifacts.json` and `metadata.json` of a version, the files of a version with their download URLs, and file downloads.
- Two-step upload: send the files, then publish the version atomically, with checks of the checksums, `artifacts.json` and `metadata.json`.
- `artifacts.json` rewritten at publish: each `path` becomes the download URL of the file.
- Upload token, quotas, staging purge, audit log, HTTPS, configuration file and `config` command.
- Release archives for Linux, macOS and Windows (amd64, arm64), and container images on GitHub Container Registry and Docker Hub.

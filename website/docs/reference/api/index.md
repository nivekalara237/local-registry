---
title: HTTP API
description: Conventions shared by every route of the Local Registry HTTP API, and the list of all routes.
sidebar_label: Overview
---

The HTTP API lets you inspect published versions and publish new ones.

The table below explains what each route returns. The links open pages with details on parameters and responses.

## Base URL

The server listens on `http://localhost:8077` by default (`--address`, `--port`), or on `https://` when TLS is enabled. Behind a reverse proxy, set `--public-url` (for example `https://registry.corp.example`): the download URLs the server writes (`release.json`, the rewritten `artifacts.json`, `POST /releases`) then become absolute URLs under it. Without it they are relative paths such as `/bridge/artifacts/v1.4.2/files/bridge_1.4.2_linux_amd64.tar.gz`.

## Routes

| Method | Route | Auth | Returns | Page |
| --- | --- | --- | --- | --- |
| `GET` | `/products` | — | Every product, with its latest version | [Products](./products.md) |
| `GET` | `/products/search` | — | The products that match criteria, one page at a time | [Products](./products.md) |
| `GET` | `/releases/search?publishedBy=` | — | The versions one caller published, newest first, one page at a time | [Products](./products.md#search-releases-by-publisher) |
| `GET` | `/{product}/index` | — | `index.json`: the product card and its versions | [Products](./products.md) |
| `GET` | `/{product}/releases/{version}` | — | `release.json` of a version (`latest` allowed) | [Products](./products.md) |
| `GET` | `/{product}/artifacts` | — | `artifacts.json` of the latest version | [Artifacts](./artifacts.md) |
| `GET` | `/{product}/artifacts/{version}` | — | `artifacts.json` of a version | [Artifacts](./artifacts.md) |
| `GET` | `/artifacts/metadatas/{product}` | — | `metadata.json` of a version (default: latest) | [Artifacts](./artifacts.md) |
| `GET` | `/artifacts/all` | — | Raw catalogue files of every directory | [Artifacts](./artifacts.md) |
| `GET` | `/healthz`, `/livez` | — | Liveness probe | [Artifacts](./artifacts.md) |
| `GET` | `/whoami` | always | The authenticated caller | [Who am I](#who-am-i) |
| `POST`, `DELETE` | `/auth/session` | login | Log in and out with a cookie (`auth.session.enable`) | [Login session](#login-session) |
| `GET`, `POST` | `/auth/oidc/{name}/login` | — | Log in with an identity provider: by redirect, or with a password (`auth.type: oidc`) | [OIDC login](#oidc-login) |
| `GET` | `/auth/oidc/{name}/callback` | — | Where the identity provider sends the browser back | [OIDC login](#oidc-login) |
| `GET` | `/{product}/artifacts/{version}/files/{name}` | — | A file of a published version | [Downloads](./downloads.md) |
| `GET` | `/assets/binary/{filePath}` | — | A public file, by its path | [Downloads](./downloads.md) |
| `GET` | `/assets/checksum/{filename}` | — | Same as `/assets/binary` | [Downloads](./downloads.md) |
| `PUT` | `/{product}/artifacts/{version}/files/{name}` | token | Upload one file to staging | [Upload](./upload.md) |
| `POST` | `/{product}/artifacts/{version}/publish` | token | Check and publish a version | [Upload](./upload.md) |
| `GET` | `/capabilities` | — | What the server supports for large files | [Upload](./upload.md#large-file-upload) |
| `POST` | `/{product}/artifacts/{version}/uploads` | token | Announce a large file | [Upload](./upload.md#large-file-upload) |
| `PUT` | `/{product}/artifacts/{version}/uploads/{id}/parts/{n}` | token | Send a part of it | [Upload](./upload.md#large-file-upload) |
| `GET` | `/{product}/artifacts/{version}/uploads/{id}` | token | The parts received | [Upload](./upload.md#large-file-upload) |
| `POST` | `/{product}/artifacts/{version}/uploads/{id}/complete` | token | Check and stage the file | [Upload](./upload.md#large-file-upload) |
| `DELETE` | `/{product}/artifacts/{version}/uploads/{id}` | token | Cancel | [Upload](./upload.md#large-file-upload) |
| `POST` | `/releases/{product}/{version}` | — | Files of a version with their download URL | [Legacy](./legacy.md) |
| `POST` | `/releases/{version}` | — | Deprecated: `/releases/gitlab/{version}` | [Legacy](./legacy.md) |

Read routes need no authentication by default. The upload routes and `/whoami` need credentials: the upload token (`Authorization: Bearer`), with `auth.type: basic` a user (`Authorization: Basic`), or with `auth.type: oauth2` a token of a trusted issuer (`Authorization: Bearer`). The upload routes also need the `publish` permission. With `--anonymous-read=false`, the read routes need credentials holding the `read` permission too; `/healthz`, `/livez`, `/capabilities` and `/registry/json-schema` stay public. See [Authentication](../../operations/authentication.md).

## Names

`{product}`, `{version}` and `{name}` must match `[A-Za-z0-9._-]+` and be neither `.` nor `..`.

- A refused name gives `404` on read routes and `400` on upload routes.
- `latest` is a valid **read** version: the latest version of the product (see [Latest](../../concepts/latest.md)). It is not an upload version.
- The product names `products`, `capabilities` and `whoami` are reserved.
- The version names `artifacts.json`, `artifacts.goreleaser.json`, `release.json` and `index.json` are reserved: their directory would take the place of a product file.

Each path variable is **one segment**. In `/assets/binary/{filePath}`, encode `/` as `%2F`. Names are decoded once: `%252F` stays `%2F`. A literal `..` or `//` in the URL gets a `301` redirect to the cleaned path.

## Who am I

`GET /whoami` returns the caller the server authenticated. It always needs credentials, whatever `--anonymous-read`, and changes nothing: a client checks its credentials with it before keeping them.

```sh
curl -u alice:the-password https://registry.corp.example/whoami
```

```json
{
  "method": "basic",
  "name": "alice",
  "subject": "basic:alice",
  "scopes": ["read", "publish"]
}
```

With the upload token:

```json
{
  "method": "token",
  "name": "upload-token",
  "subject": "token:4ae3c36ce073",
  "scopes": ["read", "publish", "delete", "update-product"],
  "tokenId": "4ae3c36ce073"
}
```

With an OAuth2 token:

```json
{
  "method": "oauth2",
  "name": "alice",
  "email": "alice@corp.example",
  "subject": "oauth2:keycloak:8f3c…",
  "scopes": ["read", "publish"],
  "roles": ["lr-publishers"]
}
```

| Field | Content |
| --- | --- |
| `method` | `token`, `basic`, `oauth2`, or `oidc` for a session opened by an [OIDC login](#oidc-login). |
| `name` | The user name, `upload-token`, or the name read in an OAuth2 token (`claims.name`). |
| `email` | The email read in an OAuth2 token, when `claims.email` is set. |
| `subject` | How the audit log and `publishedBy` name the caller: `basic:<user>`, `oauth2:<issuer>:<sub>`, or `token:<token_id>` (`publishedBy` holds the `token_id` alone). |
| `scopes` | The [permissions](../../operations/authentication.md#permissions) granted to the caller: `read`, `publish`, `delete`, `update-product`. All of them for the upload token. |
| `roles`, `tokenPermissions` | What the server read in an OAuth2 token (`claims.roles`, `claims.permissions`), before turning it into permissions. Handy to check a claim path. |
| `tokenId` | The `token_id` of the upload token (method `token` only). |
| `csrfToken` | The anti-CSRF token of the session, when `/whoami` is called with the session cookie. A write with the cookie sends it in `X-CSRF-Token`. |

No secret is ever returned. The answer carries `Cache-Control: no-store`. `401` with bad or missing credentials, `403` when the server has no authentication. A server older than this route answers `404`.

With [login sessions](../../operations/security.md#login-sessions), `/whoami` also accepts the session cookie, and then gives `csrfToken`.

## Login session

Only with `auth.session.enable: true`; otherwise these routes answer `404`. For browsers: other clients send `Authorization` on every request.

`POST /auth/session` logs in with the credentials of the `Authorization` header (Basic, the upload token or an OAuth2 token), with an empty body. A session opened with an OAuth2 token ends when the token expires, if that comes first: `Max-Age` says so. It answers `200`, the same JSON as `/whoami` with the `csrfToken` of the session, and the cookie:

```
Set-Cookie: __Host-lr_session=<id>; Path=/; Max-Age=86400; HttpOnly; Secure; SameSite=Strict
```

| Status | When |
| --- | --- |
| `400 sessions need https` | Plain http to another host than `localhost` or a loopback address. |
| `401` | Bad or missing credentials, with the usual `WWW-Authenticate` challenges. |
| `403` | The page's `Origin` is neither in `cors.allowed-origins` nor the server's own. |
| `429` | 5 failed logins within a minute from this address for this user; `Retry-After` gives the wait in seconds. |

A cookie sent with the login is never reused: its session ends and a new id is issued.

`DELETE /auth/session` ends the session of the cookie and clears it (`Max-Age=0`). It always answers `204`, even without a session.

With the cookie, every `GET` and `HEAD` is authenticated. An unknown or expired cookie answers `401` and clears the cookie. A write (`POST`, `PUT`, `DELETE`) with the cookie and no `Authorization` also needs the header `X-CSRF-Token: <csrfToken>`; otherwise `403 X-CSRF-Token required: …`. A request with `Authorization` is authenticated by it, whatever cookie it sends. See [Writes with the cookie](../../operations/security.md#writes-with-the-cookie).

When a request carries `X-Requested-With: localreui`, a `401` announces `WWW-Authenticate: Session` only, so the browser does not show its own login window. `GET /capabilities` tells a client whether sessions are on:

```json
"auth": {
  "schemes": ["basic", "bearer"],
  "session": true
}
```

## OIDC login

Only with `auth.type: oidc`, for the issuers that have a `login` block; otherwise `404`. The routes stay public with `--anonymous-read=false`. Their answers carry `Cache-Control: no-store` and `Referrer-Policy: no-referrer`. See [OIDC](../../operations/authentication.md#oidc).

**By redirect** (`login.redirect`, on by default):

1. `GET /auth/oidc/{name}/login?return_to=/products/bridge` answers `302` to the login page of the provider, with PKCE (`S256`), a `state` and a `nonce`, and sets the cookie of the login:

   ```
   Set-Cookie: __Host-lr_oidc=<state>; Path=/; Max-Age=300; HttpOnly; Secure; SameSite=Lax
   ```

   `return_to` is a path of the web interface, starting with a single `/` (default `/`). The login must end within 5 minutes.
2. The provider sends the browser to `GET /auth/oidc/{name}/callback?code=…&state=…`. The registry checks the state against the cookie, trades the code, checks the ID token, opens the session and answers `303` to `ui.public-url` + `ui.base-path` + `return_to`, with the session cookie. On failure, the `303` goes to the same address with `?login_error=denied`, `expired` or `failed`, and no session.

| Status | When |
| --- | --- |
| `400 sessions need https` | Plain http to another host than `localhost` or a loopback address. |
| `400 invalid return_to` | `return_to` is not a path of this site: `//host`, a URL, more than 2048 characters. |
| `404 no redirect login for issuer "<name>"` | No such issuer, or its redirect is off. |
| `502 identity provider unavailable: retry later` | The discovery document of the provider cannot be read. |
| `503 too many logins in progress: retry later` | 1000 logins have been started in the last 5 minutes and not finished; `Retry-After: 60`. |

**With a password** (`login.self-login: true`): `POST /auth/oidc/{name}/login`, with `Content-Type: application/json` and the body `{"username": "alice", "password": "…"}` (4 KiB at most). The registry checks them with the provider (password grant) and answers like `POST /auth/session`: `200`, the caller with its `csrfToken`, and the session cookie.

| Status | When |
| --- | --- |
| `400 sessions need https` | Plain http to another host than `localhost` or a loopback address. |
| `400 invalid JSON body: …` | The body is not the JSON above. |
| `401 invalid user name or password` | Whatever the cause: wrong password, refused ID token… The audit log gives the `reason`. |
| `403` | The page's `Origin` is neither in `cors.allowed-origins` nor the server's own. |
| `404 no self-login for issuer "<name>"` | No such issuer, or its self-login is off. |
| `415` | No `Content-Type: application/json`. |
| `429 too many failed logins: retry later` | 5 failures within a minute from this address for this user; `Retry-After` gives the wait. |
| `502 identity provider unavailable: retry later` | The provider cannot be reached. |

The logout of the registry is `DELETE /auth/session`, as for any session. `GET /capabilities` lists the logins the web interface may offer, in the order of the configuration, without any client id nor secret:

```json
"auth": {
  "schemes": ["bearer"],
  "session": true,
  "oidc": [
    {"name": "keycloak", "label": "Keycloak", "redirect": true, "selfLogin": false,
     "login": "/auth/oidc/keycloak/login", "logout": "/auth/oidc/keycloak/logout"}
  ]
}
```

`logout` is there only when the provider offers the [logout at the provider](../../operations/authentication.md#log-out-at-the-provider) (its `end_session_endpoint`) and the registry knows where it comes back.

**Logout at the provider**: the web interface submits a form (a page navigation, not a `fetch`) to `POST /auth/oidc/{name}/logout`, with `Content-Type: application/x-www-form-urlencoded` and the fields `csrf_token` (the `csrfToken` of the session) and `return_to` (a path of the web interface, default `/`); 4 KiB at most. The page that submits it must not use `Referrer-Policy: no-referrer`: the browser would then send `Origin: null`, refused with `403`.

1. With a session of this provider and its `csrfToken`, the session ends and the registry answers `200` with a page that posts `id_token_hint`, `client_id`, `post_logout_redirect_uri` and `state` to the `end_session_endpoint` of the provider. Without a session, the page posts the same fields without `id_token_hint`: the provider asks the person to confirm. The browser always reaches the provider from this page, never by a redirect: the `form-action` of the web interface's CSP also applies to the redirects that follow its form.
2. The provider sends the browser to `GET /auth/oidc/{name}/logout/callback?state=…`, which answers `303` to `ui.public-url` + `ui.base-path` + `return_to`, with `?logout=done`. An unknown state goes to the root of the web interface.

| Status | When |
| --- | --- |
| `303` to the web interface with `?logout_error=failed` | A wrong or missing `csrf_token`, a session that is not an OIDC login of this provider, or a provider out of reach. The session stays. |
| `400 sessions need https` | Plain http to another host than `localhost` or a loopback address. |
| `400 invalid return_to` | `return_to` is not a path of this site. |
| `403` | The page's `Origin` is neither in `cors.allowed-origins` nor the server's own. |
| `404 no logout at issuer "<name>"` | No such issuer, no `end_session_endpoint`, or no logout callback known. |
| `415` | Not a form (`application/x-www-form-urlencoded`). |
| `503 too many logins in progress: retry later` | As for the redirect login; `Retry-After: 60`. |

## Methods

Every `GET` route also answers `HEAD`. A wrong method answers `405` with an `Allow` header. An unknown path answers `404 page not found` as plain text.

## Responses and errors

JSON routes answer `Content-Type: application/json`. On error, the body is:

```json
{
  "error": "version bridge/v1.4.2 is already published and cannot be changed"
}
```

File routes (downloads) and routing errors answer plain text.

The `error` message is meant for humans and scripts. For a `500`, it is always `internal error`: the real cause is only written to the server log (and to the audit log for upload routes). Every message is listed in [Errors](../errors.md).

| Status | Meaning |
| --- | --- |
| `200` | OK |
| `201` | File uploaded to staging |
| `301` | Path cleaned (`..`, `//`) |
| `400` | Invalid name or parameter, reserved name |
| `401` | Missing or wrong token, with `WWW-Authenticate: Bearer` |
| `403` | Upload disabled: no token configured on the server |
| `404` | Not found, or name refused on a read route |
| `405` | Wrong method |
| `409` | Version already published |
| `413` | File or version too large |
| `422` | Content refused: `registry.yaml`, `CHANGELOG.md`, checksums, `artifacts.json`, `metadata.json`, or a quota on files |
| `500` | Internal error; the cause is only in the server log |
| `507` | Staging area full, or disk almost full |

## Authentication

The upload routes require `Authorization: Bearer <token>` (the upload token or an OAuth2 token), or `Authorization: Basic …` for a user of `auth.type: basic`, checked before anything else, then the `publish` permission. A `401` carries one `WWW-Authenticate` header per accepted scheme; a `403 permission publish required` means valid credentials without that permission. See [Upload](./upload.md) and [Authentication](../../operations/authentication.md).

Send the header to curl on its standard input, so the token never appears in the process list:

```sh
printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" |
  curl -fsS -H @- -X POST https://registry.corp.example/bridge/artifacts/v1.4.2/publish
```

## Freshness

The server reads the disk at each request and keeps no cache: a file copied by hand under the asset path is visible at once.

## Timeouts

| Timeout | Value | Scope |
| --- | --- | --- |
| Reading request headers | 5 s | all requests |
| Writing the response | **20 s** | every route except upload, publish and file downloads |
| Download inactivity | 20 s | file downloads: between two chunks sent |
| Read and write | 30 min | `PUT …/files/{name}`, `POST …/publish`, `PUT …/parts/{n}`, `POST …/complete` |
| Idle keep-alive connection | 60 s | all connections |

A download has no total time limit. It is cut only when it stalls for 20 s: resume it with `Range` (`curl -C -`).

With `storage-downloads: redirect` (bucket only), the file routes answer `GET` with `302` to a signed URL of the bucket: follow it (`curl -L`). `HEAD`, `304` and `404` are answered by the server. See [Signed downloads](../cli.md#signed-downloads).

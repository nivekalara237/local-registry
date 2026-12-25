---
title: Security
description: The security model of Local Registry, what is public, how to protect the reads, login sessions, and how to deploy behind HTTPS.
---

This page describes what Local Registry protects, what it leaves open on purpose, and how to deploy it safely. Read it before you expose the server beyond `localhost`. How publishers prove who they are (token, Basic users, OAuth2) has its own page: [Authentication](authentication.md).

## The model in one table

| Action | Who can do it | Protection |
| --- | --- | --- |
| Read the catalogue, `release.json`, `index.json` | Anyone who reaches the server, by default | None by default. With `--anonymous-read=false`, credentials holding the `read` permission. See [Protect the reads](#protect-the-reads). |
| Download a published file | Same as reading | Integrity comes from sha256 checksums. See [Integrity](../concepts/integrity.md). |
| Upload files, publish a version | Callers holding the `publish` permission: the upload token, Basic users, OAuth2 tokens | `Authorization: Bearer <token>` or `Authorization: Basic …`. See [Authentication](authentication.md). |
| Change or delete a published version | Nobody through the API | Published versions are immutable (`409`). Only a person with access to the disk can change them. |
| Read the audit log, the staging area | Nobody through the API | Never served. |

> [!IMPORTANT]
> By default, reads are public. If your releases are confidential, start the server with `--anonymous-read=false`, and keep it on a private network.

## Authentication

The `auth` section of the [configuration file](configuration.md#configuration-file) chooses how publishers prove who they are, with `auth.type`:

| `auth.type` | Who publishes | Header |
| --- | --- | --- |
| `token` (default) | Holders of the upload token | `Authorization: Bearer <token>` |
| `basic` | The configured users, and the upload token when one is set | `Authorization: Basic base64(user:password)`, or `Bearer <token>` |
| `oauth2` (alias `jwt`) | Holders of a token signed by a trusted identity provider or CI, and the upload token when one is set | `Authorization: Bearer <token>` |
| `oidc`, `ldap` <Soon /> | Not implemented yet: the server refuses to start with them | — |

Each caller then gets [permissions](authentication.md#permissions) (`read`, `publish`…) that the routes check. A `401` answer carries one `WWW-Authenticate` header per accepted scheme, so a client knows what to send; a `403 permission <name> required` means the credentials are valid but not allowed to do this.

Secrets are never printed or logged: the upload token appears as its `token_id`, users as `basic:<name>`, OAuth2 callers as `oauth2:<issuer>:<sub>`. Every method, with examples for Keycloak, Casdoor, Dex, GitLab CI and GitHub Actions, is described in [Authentication](authentication.md).

> [!WARNING]
> `--disable-generate-token=false` prints a generated token on standard output. systemd, Docker, Kubernetes and CI often keep that output. Use a fixed token anywhere logs are retained.

## Protect the reads

By default, anyone who reaches the server can read and download. With `--anonymous-read=false` (or `LOCAL_REGISTRY_ANONYMOUS_READ=false`, or `anonymous-read: false` in the file), every route needs credentials holding the `read` permission, except:

| Path | Why it stays public |
| --- | --- |
| `/healthz`, `/livez` | Health checks of Docker, Kubernetes and load balancers send no credentials. |
| `/capabilities` | Tells a client how to upload and authenticate. |
| `/registry/json-schema` | The JSON schema of the standard. |

- A caller needs the `read` permission: the upload token has it, a Basic user without `scopes` has it, an OAuth2 token has it unless the issuer's `permissions` block leaves it out. See [Permissions](authentication.md#permissions).
- The upload and publish routes ask for `publish` only, and `/whoami` for no permission: a pipeline allowed to publish does not need to read.
- Bad credentials get `401` and an `auth_failed` event in the [audit log](audit-log.md); valid credentials without `read` get `403` and a `permission_denied` event.
- The server refuses to start with `--anonymous-read=false` and no credentials at all (no token, no user, no issuer).
- The web interface asks for credentials after a `401` and sends them on every request. With [login sessions](#login-sessions), it logs in once and reads with a cookie.

## Login sessions

With `auth.session.enable: true`, a browser logs in once on `POST /auth/session` (with a Basic password, the upload token or an OAuth2 token) and then reads with a cookie, instead of sending `Authorization` on every request. curl, localrectl and CI keep sending the header. Off by default: without it, nothing changes.

```yaml
auth:
  type: basic
  basic:
    file: /etc/local-registry/users.yaml
  session:
    enable: true
    idle-timeout: 1h        # ends a session unused for that long
    absolute-timeout: 24h   # ends a session that long after the login, however active
    max-per-user: 10        # a new login drops the oldest session beyond it
```

- **The cookie reads, never writes.** It authenticates `GET` and `HEAD` only, and the logout. Uploading and publishing always need the `Authorization` header, so a page of another site cannot make a browser publish.
- **The cookie**: `__Host-lr_session`, `Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`, valid for `absolute-timeout`. A page script cannot read it. Each login gets a new random id (256 bits); the server keeps only its SHA-256.
- **In memory**: a restart logs everybody out. Changing a password or the token also needs a restart, which ends every session.
- **OAuth2 tokens**: a session opened with a token ends when the token expires, if that comes before `absolute-timeout`. The session keeps the permissions the token had at login.
- **HTTPS required**: a login over plain http is refused (`400 sessions need https`), except on `localhost` and loopback addresses. Behind a TLS reverse proxy, the proxy must send `X-Forwarded-Proto: https`. Safari refuses `Secure` cookies on `http://localhost`: test with Chrome or Firefox, or over https.
- **Password guessing**: after 5 failed logins within a minute from one address for one user, the login answers `429` with `Retry-After`, for 1 minute, then 2, 4… up to 15. Behind a reverse proxy, all clients share its address.
- **Origins**: a login or logout from a page of another origin than `cors.allowed-origins` and the server's own is refused with `403`. See [CORS](#cors).
- **Audit**: `session_login`, `session_login_failed`, `session_logout`, `session_expired`, with the `subject` and the `user_agent`; never the cookie. See [Audit log](audit-log.md).

The routes are described in [Login session](../reference/api/index.md#login-session).

## HTTPS

Without TLS, everything travels in clear text, the token included. When upload is enabled on an address other than loopback without TLS, the server starts with this warning:

```
warning: upload is enabled on 0.0.0.0 without TLS: the token or the passwords travel in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)
```

You have two options.

### Option 1: TLS in the server

```sh
local-registry serve --asset-path /srv/registry --address 0.0.0.0 --port 8443 \
  --tls-cert /etc/local-registry/fullchain.pem --tls-key /etc/local-registry/privkey.pem
```

- The server speaks HTTPS only, with TLS 1.2 or later. A plain HTTP request gets `400 Client sent an HTTP request to an HTTPS server.`
- The certificate is loaded at startup. An invalid pair stops the server with exit code `1`. Restart it to load a renewed certificate.

### Option 2: a TLS reverse proxy (recommended)

Terminate TLS in your load balancer, Ingress controller or proxy, and keep the registry on a private address. Configure the proxy for uploads:

| Proxy setting | Value |
| --- | --- |
| Request body size | At least `--max-upload-mb` (200 MiB by default). |
| Read and send timeouts on `/…/artifacts/…/files/…` and `/…/publish` | Up to 30 minutes, the server's own upload limit. |
| Request buffering | Off for uploads if your proxy supports it, so large files stream through. |

Then set `public-url` to the address clients use (`https://registry.corp.example`), so the download URLs the registry writes point to the proxy.

The server logs the `X-Forwarded-For` header it receives, as `forwarded_for`, but does not trust it: the `remote` field is always the TCP peer, here your proxy.

## CORS

By default, a web page of another origin cannot read the API. The server sends the CORS headers to the origins of `cors.allowed-origins` (configuration file), or, in the `-ui` build, to its own web interface. Only reads (`GET`, `HEAD`) are allowed, without cookies, with an `Authorization` header when reads are protected: the upload and publish routes never get these headers, so a web page cannot publish, even if it holds a token. `*` is refused. With [login sessions](#login-sessions), these origins may also send the session cookie (`Access-Control-Allow-Credentials: true`) and log in and out on `/auth/session`. See [Web interface](./web-interface.md#cors).

## What is public on disk

Only two trees under the asset path are ever served:

| Tree | Content | Served |
| --- | --- | --- |
| `bin.local/assets/` | Published versions | Yes |
| `assets/` | Legacy tree, read by `POST /releases` | Yes |
| `bin.local/.uploads/` | Staging: uploaded, not yet published | Never |
| `bin.local/.uploads-tmp/` | Files being received | Never |
| `bin.local/audit.log` | Audit log, mode `0600` | Never |
| Anything else | | Never |

- Hidden files and directories (names starting with `.`) are never served.
- The file download routes refuse a symbolic link that leaves the version directory. Catalogue and upload routes follow links found on disk: do not put links in the asset path.
- The server refuses to start if `--audit-log` points into a public tree.

Grant write access to the asset path to the service user only. Anyone who can write there can change published files.

## Hardening checklist

- [ ] Upload token of 32 random bytes, stored in a secret manager, never in a repository.
- [ ] HTTPS, in the server or in a reverse proxy; `public-url` set to the HTTPS address.
- [ ] The service runs as a dedicated, unprivileged user (`registry`, uid `10001` in the image).
- [ ] The asset path and the configuration file belong to that user only; the file is mode `0600`.
- [ ] Confidential releases: `--anonymous-read=false`, and read access restricted at the network level.
- [ ] With `auth.type: basic`: the configuration and users files are mode `0600`, and HTTPS is on.
- [ ] Each publisher holds only the permissions it needs: `publish` for pipelines, `read` for readers. See [Permissions](authentication.md#permissions).
- [ ] With `auth.type: oauth2`: each issuer has an `audience`, and a CI issuer granting `any-token` is fenced by `required-claims`.
- [ ] The audit log is collected and retained. See [Audit log](audit-log.md).
- [ ] Container images are pinned to an exact version and their signature is verified. See [Install](install.md).
- [ ] One server per asset path.
- [ ] With the web interface, `ui.public-url` and `cors.allowed-origins` hold the exact addresses people use: no other origin can read the API from a browser.

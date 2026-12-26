---
title: Command line
description: Every command, flag, environment variable and configuration key of the Local Registry binary, with its exit codes.
sidebar_label: Command line
---

`local-registry` is a single binary. `serve` runs the server; `config` shows the configuration `serve` would use. This page lists every setting; [Configuration](../operations/configuration.md) explains how to choose them.

## Commands

| Command | Effect |
| --- | --- |
| `serve` | Run the server until `SIGINT` or `SIGTERM`. |
| `config` | Resolve and validate the configuration exactly as `serve` does, print each setting with its source, start nothing. |
| `version` (or `--version`, `-v`) | Print `local-registry v1.4.2 (go1.27.2, linux/amd64, commit 9c9d7664ceef)`. |
| `completion bash\|zsh\|fish\|powershell` | Print a shell completion script. |
| `help [command]` (or `-h`, `--help`) | Help. `serve --help` lists every flag with its environment variable and default. |

`local-registry` alone prints the help.

```sh
local-registry serve --asset-path /srv/registry
local-registry config --config /etc/local-registry/config.yaml
```

## Where settings come from

Each setting is taken from the first source that defines it:

1. the command-line flag: `--port 9000`;
2. the environment variable: `LOCAL_REGISTRY_` + the flag name in upper case, `-` replaced by `_`: `LOCAL_REGISTRY_PORT=9000`;
3. the YAML file given by `--config` (or `LOCAL_REGISTRY_CONFIG`): `port: 9000`;
4. the default.

Flags are written `--port 8077` or `--port=8077`; a single dash (`-port`) is refused. A boolean takes `=`: `--disable-generate-token=false`.

## Settings

| Flag | Environment variable | Default | Description |
| --- | --- | --- | --- |
| `--config` | `LOCAL_REGISTRY_CONFIG` | — | YAML configuration file. No file is read without it. |
| `--asset-path` | `LOCAL_REGISTRY_ASSET_PATH` | **required** | Root of all data; must be an existing directory. The working directory is never used by default. |
| `--address` | `LOCAL_REGISTRY_ADDRESS` | `localhost` | Listen address; `0.0.0.0` for every interface. |
| `--port` | `LOCAL_REGISTRY_PORT` | `8077` | Listen port, 0 to 65535; `0` picks a free port. |
| `--tls-cert` | `LOCAL_REGISTRY_TLS_CERT` | — | PEM certificate (chain). With `--tls-key`, the server speaks HTTPS only. |
| `--tls-key` | `LOCAL_REGISTRY_TLS_KEY` | — | PEM private key. Both TLS settings or neither. |
| `--max-upload-mb` | `LOCAL_REGISTRY_MAX_UPLOAD_MB` | `200` | Largest uploaded file, MiB. `0` or less means 200. |
| `--max-version-mb` | `LOCAL_REGISTRY_MAX_VERSION_MB` | `2048` | Bytes staged per version, MiB. `0`: no limit. |
| `--max-version-files` | `LOCAL_REGISTRY_MAX_VERSION_FILES` | `100` | Files staged per version. `0`: no limit. |
| `--max-staging-mb` | `LOCAL_REGISTRY_MAX_STAGING_MB` | `10240` | Bytes staged for all versions together, MiB. `0`: no limit. |
| `--min-free-mb` | `LOCAL_REGISTRY_MIN_FREE_MB` | `1024` | Disk space an upload must leave free, MiB. `0`: no check. |
| `--staging-ttl` | `LOCAL_REGISTRY_STAGING_TTL` | `24h` | Purge staged versions untouched for this long. A Go duration: `0` (never) or at least `1h`. |
| `--max-chunked-upload-mb` | `LOCAL_REGISTRY_MAX_CHUNKED_UPLOAD_MB` | `1048576` | Largest file of a [large file upload](../guides/publish-large-files.md), MiB (1 TiB). |
| `--max-upload-sessions` | `LOCAL_REGISTRY_MAX_UPLOAD_SESSIONS` | `32` | Large file uploads running at once, for the whole registry. |
| `--upload-session-ttl` | `LOCAL_REGISTRY_UPLOAD_SESSION_TTL` | `0` | How long an interrupted large file upload is kept. `0`: as long as `staging-ttl`. Otherwise at least `1h`. |
| `--upload-part-mb` | `LOCAL_REGISTRY_UPLOAD_PART_MB` | `64` | Size of the pieces of a large file, MiB. The default suits most networks. |
| `--audit-log` | `LOCAL_REGISTRY_AUDIT_LOG` | `<asset-path>/bin.local/audit.log` | Audit log file. Refused inside `bin.local/assets/` or `assets/`, which are downloadable. |
| `--public-url` | `LOCAL_REGISTRY_PUBLIC_URL` | — | Address clients reach the server at, such as `https://registry.corp.example` (a path prefix is allowed). Makes the download URLs the server writes absolute. Empty: relative URLs. |
| `--disable-generate-token` | `LOCAL_REGISTRY_DISABLE_GENERATE_TOKEN` | `true` | `=false`: generate a random upload token at startup when none is configured. |
| `--debug` | `LOCAL_REGISTRY_DEBUG` | `false` | Write debug messages on standard error: storage operations, upload and download progress. Never in the audit log. See [Monitoring](../operations/monitoring.md#debug-output). |
| `--anonymous-read` | `LOCAL_REGISTRY_ANONYMOUS_READ` | `true` | `false`: every read needs credentials holding the `read` permission, except `/healthz`, `/livez`, `/capabilities` and `/registry/json-schema`. See [Protect the reads](../operations/security.md#protect-the-reads). |
| `--disable-ui` | `LOCAL_REGISTRY_DISABLE_UI` | `false` | `true`: do not start the web interface, even in the `-ui` build. The other interface settings are only in the [configuration file](#web-interface-and-cors). |
| `--storage-type` | `LOCAL_REGISTRY_STORAGE_TYPE` | `disk` | Where the published versions are stored: `disk` (the asset path) or `s3` (a bucket). |
| `--storage-staging` | `LOCAL_REGISTRY_STORAGE_STAGING` | `local` for `disk` | Where uploads wait for their publication: `local` (the asset path) or `remote` (the storage of `storage-type`). `remote` needs an object storage. |
| `--storage-bucket` | `LOCAL_REGISTRY_STORAGE_BUCKET` | — | Bucket of `storage-type: s3`; required with it. |
| `--storage-prefix` | `LOCAL_REGISTRY_STORAGE_PREFIX` | — | Key prefix inside the bucket, such as `registry/`. |
| `--storage-cache-ttl` | `LOCAL_REGISTRY_STORAGE_CACHE_TTL` | `5m` | With a bucket, how long the product list and the indexes are kept in memory. `0`: not cached. The disk is never cached. |
| `--storage-downloads` | `LOCAL_REGISTRY_STORAGE_DOWNLOADS` | `proxy` | How files are downloaded from a bucket: `proxy`, the server streams them; `redirect`, the server answers `302` to a URL of the bucket signed for `storage-signed-url-ttl`, and the client downloads from the bucket. `redirect` needs `storage-type: s3`. See [Signed downloads](#signed-downloads). |
| `--storage-signed-url-ttl` | `LOCAL_REGISTRY_STORAGE_SIGNED_URL_TTL` | `5m` | With `redirect`, how long a signed URL is valid, from `1m` to `168h`. A download started before the end goes on after it. |
| `--storage-s3-region` | `LOCAL_REGISTRY_STORAGE_S3_REGION` | `AWS_REGION` or the AWS profile | Region of the bucket, such as `eu-west-3`. |
| `--storage-s3-endpoint` | `LOCAL_REGISTRY_STORAGE_S3_ENDPOINT` | AWS | Endpoint of an S3-compatible store, such as `http://minio:9000`. |
| `--storage-s3-public-endpoint` | `LOCAL_REGISTRY_STORAGE_S3_PUBLIC_ENDPOINT` | `storage-s3-endpoint` | Endpoint written in signed URLs, when clients reach the bucket at another address than the server (`http://minio:9000` inside Docker, `https://files.example.com` outside). |
| `--storage-s3-path-style` | `LOCAL_REGISTRY_STORAGE_S3_PATH_STYLE` | `false` | `true`: address the bucket as `<endpoint>/<bucket>` (MinIO and some compatible stores). |
| *(no flag)* | `LOCAL_REGISTRY_UPLOAD_TOKEN` | — | Upload token; config key `auth.token.value` (or `upload-token`). Empty, without Basic users: upload is disabled (`403`). |

The quotas are explained in [Quotas and staging](../operations/quotas-and-staging.md).

**S3.** No setting holds a credential: they come from the default chain of the AWS SDK (`AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, `AWS_PROFILE`, IAM role). For a private CA, set `AWS_CA_BUNDLE`. The credentials need `s3:ListBucket` on the bucket, and `s3:GetObject`, `s3:PutObject` and `s3:DeleteObject` on its keys: without `s3:ListBucket`, S3 answers `403` instead of `404` for a missing key, and every lookup fails. At startup, the server checks that the bucket is reachable and, when upload is enabled, writable; otherwise it stops with exit code `1`. The asset path still holds the uploads being received and the audit log.

With a bucket, the server trusts the `index.json` files it wrote, keeps the product list and the indexes in memory for `storage-cache-ttl`, and empties that cache at each publication. It also follows the staged files in memory for the quotas, instead of listing the staging at each upload. A change made to the bucket by hand (a restore, a removed version) shows after at most `storage-cache-ttl`, or at once after a restart.

### Signed downloads

With `storage-downloads: redirect`, the file routes (`/{product}/artifacts/{version}/files/{name}`, `/assets/binary/…`) check the request as in `proxy` mode (published version, public file), then:

| Request | Answer |
| --- | --- |
| `GET` | `302 Found` to a URL of the bucket signed for `storage-signed-url-ttl`, with `Cache-Control: no-store`. The bucket sends the file, under its name (`Content-Disposition`). |
| `GET` with `Range` | `302`: the client sends `Range` again to the bucket, which answers `206`. |
| `GET` with `If-None-Match` or `If-Modified-Since` that matches | `304`, from the server: nothing leaves the bucket. |
| `HEAD` | `200` with the size and headers of the file, from the server: a URL signed for `GET` does not take a `HEAD`. |
| A missing file | `404`, from the server. |

The URLs in `release.json` do not change: they name the server, which redirects. The server no longer carries the bytes, and the 20-second inactivity limit no longer applies. The data transfer out of the bucket is billed the same.

- **Clients must follow redirects**: `curl -L`, `wget` and Go clients do. Go and curl drop the `Authorization` header when a redirect leaves the host: the upload token is never sent to the bucket.
- **Clients must reach the bucket.** If they reach it at another address than the server, set `storage-s3-public-endpoint`.
- **A signed URL grants access to the file until it expires**: the server never logs it, but it may show in the logs of a proxy. It holds the access key ID, never the secret. Keep the ttl short.
- **Temporary credentials** (IAM role, SSO): a signed URL expires when the session that signed it does, even before its ttl.

Each object the server writes carries its SHA-256 in the metadata `x-amz-meta-sha256`: a file sent in parts has no full SHA-256 checksum in S3, and publishing reads the metadata instead of downloading the file to hash it. Copies inside the bucket keep it; a copy made by hand must keep it too (`aws s3 cp` does by default), or the next publication of that file downloads it once. Files over 512 MiB are copied in parts, 4 at a time.

**Paths.** `config`, `asset-path`, `tls-cert`, `tls-key` and `audit-log` expand `$VAR`, `${VAR}`, `~` and `~/`, whatever their source: this helps where no shell runs (configuration file, systemd unit, single quotes). An unset variable is an error, not an empty string; `~user` is refused. A relative path is resolved from the working directory, not from the configuration file's directory.

## Web interface and CORS

These settings are only read from the configuration file: they have no flag and no environment variable. They are explained in [Web interface](../operations/web-interface.md).

| Key | Default | Description |
| --- | --- | --- |
| `ui.enable` | `true` | `false`: the `-ui` build serves the API only. `--disable-ui` wins over it. |
| `ui.host` | `address` | Address the interface listens on. |
| `ui.port` | `3000` | Port of the interface, 1 to 65535, other than `port`. |
| `ui.base-path` | `/` | Path the interface is served under, such as `/registry`: the `VITE_BASE_PATH` it was built with. See [Base path](../operations/web-interface.md#base-path). |
| `ui.public-url` | `http://localhost:<ui.port>` | Origin of the interface in the browser, without the base path, allowed by the API by default. |
| `ui.api-url` | `public-url`, else `http://localhost:<port>` | Address of the API the interface calls. |
| `cors.allowed-origins` | the interface's origin when it runs, else none | Browser origins allowed to read the API (`GET`, `HEAD`). `*` is refused. |

A server-only binary ignores the `ui.*` settings, apart from checking their format.

## Configuration file

The same keys as the flags, plus the nested `ui`, `cors` and `auth` keys, and `upload-token`. An unknown key, such as a typo, is refused.

```yaml
# /etc/local-registry/config.yaml (chmod 600: it holds the token)
asset-path: /srv/registry
address: 0.0.0.0
port: 8443
tls-cert: /etc/local-registry/fullchain.pem
tls-key: /etc/local-registry/privkey.pem
public-url: https://registry.corp.example:8443
max-version-mb: 4096
staging-ttl: 48h
audit-log: /var/log/local-registry/audit.log
auth:
  token:
    value: change-me
ui:
  public-url: https://ui.corp.example
  api-url: https://registry.corp.example:8443
```

## Authentication

Only the configuration file holds the `auth` section, apart from the token, which `LOCAL_REGISTRY_UPLOAD_TOKEN` may also give.

| Key | Default | Description |
| --- | --- | --- |
| `auth.type` | `token` | `token`: the upload token only. `basic`: the users below, plus the token when one is set. `oauth2` (alias `jwt`): the tokens of the issuers below, plus the upload token when one is set. `oidc`: as `oauth2`, plus the login of the web interface with the issuers that have a `login` block; needs `auth.session.enable`. <Soon /> `ldap` is not implemented yet. |
| `auth.token.value` | — | The upload token. Recommended over `upload-token`, which stays as a shortcut and may be deprecated. |
| `auth.basic.users` | — | List of `username`, `password` (base64, see below) and `scopes` (or `permissions`: a list, or `read,publish`). Without scopes, the user may only read. `${VAR}` is expanded in `password`. |
| `auth.basic.file` | — | Users file: `.csv` (`username,password,scopes`), `.json` or `.yaml`. `${VAR}` is expanded. |
| `auth.oauth2.issuers` | — | The trusted issuers: `name`, `issuer`, `audience` (required), `jwks-url` or `public-key-file` (else discovery), `algorithms`, `claims`, `permissions`, `required-claims`. `${VAR}` is expanded in `public-key-file`. See [OAuth2](../operations/authentication.md#oauth2). |
| `auth.oauth2.issuers[].login` | — | With `auth.type: oidc`, the login of people with this issuer: `client-id` and `client-secret` (required; `${VAR}` is expanded in the secret), `label`, `scopes` (default `openid, email, profile`), `redirect` (default `true`), `self-login` (default `false`), `redirect-url` (default `public-url` + `/auth/oidc/<name>/callback`), `logout-redirect-url` (default `public-url` + `/auth/oidc/<name>/logout/callback`). See [OIDC](../operations/authentication.md#oidc). |
| `auth.oauth2.clock-skew` | `60s` | Tolerance on the dates of a token. |
| `auth.oauth2.jwks-refresh` | `1h` | How often the keys of the issuers are fetched again. |
| `auth.oauth2.token.scheme`, `auth.oauth2.token.max-size` | `Bearer`, `16384` | The `Authorization` scheme of the tokens, and the longest token read, in bytes. |
| `auth.session.enable` | `false` | Login sessions: a browser logs in once and then uses a cookie. Required by `auth.type: oidc`. See [Login sessions](../operations/security.md#login-sessions). |
| `auth.session.idle-timeout` | `1h` | Ends a session unused for that long. |
| `auth.session.absolute-timeout` | `24h` | Ends a session that long after the login, however active. |
| `auth.session.max-per-user` | `10` | Sessions per caller; a new login drops the oldest beyond it. |
| `auth.oidc` | — | Accepted, ignored: the login is configured in `auth.oauth2.issuers[].login`. |
| `auth.ldap` | — | <Soon /> Accepted, not read: prepared for later. |

A Basic password is stored **encoded in base64, not hashed**: `printf '%s' 'the-password' | base64`. Permissions (`read`, `publish`, `delete`, `update-product`) are checked: an unknown name stops the server. See [Authentication](../operations/authentication.md).

## Upload token

The token is read from `LOCAL_REGISTRY_UPLOAD_TOKEN`, else from `auth.token.value`, else from the `upload-token` key. There is no `--upload-token` flag: it would show in the process list.

| Situation | Effect |
| --- | --- |
| No token, no Basic users, no OAuth2 issuer | Upload routes answer `403`. Startup prints `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled` on stderr. |
| Token or passwords in a file other users can read | Startup warns `warning: <file> holds the upload token or passwords but is readable by other users (mode <mode>): chmod 600 <file>` (`holds passwords` for a users file). |
| Token or users set, server listening on a non-loopback address without TLS | Startup warns `warning: upload is enabled on <address> without TLS: the token or the passwords travel in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)` and starts anyway, for a TLS reverse proxy. |

The token is never printed nor logged. Logs and the audit log show its `token_id`: the first 12 hex digits of its sha256.

```sh
printf %s "$LOCAL_REGISTRY_UPLOAD_TOKEN" | shasum -a 256 | cut -c1-12
```

### Generated token

With `--disable-generate-token=false` and no configured token, `serve` draws a random token (32 bytes, 64 hex digits) and prints it on **stdout only**, before the banner. It is saved nowhere and changes at each start.

```
Upload token: 9f2c4e…
  generated for this run only and saved nowhere: it changes at each start (token_id 4ae3c36ce073)
```

With a configured token, nothing is generated, the configured token stays in use, and stderr shows:

```
WARN upload token generation skipped: a token is already configured (env LOCAL_REGISTRY_UPLOAD_TOKEN) and stays in use; unset LOCAL_REGISTRY_UPLOAD_TOKEN and upload-token to get a generated one, or drop --disable-generate-token=false
```

> [!WARNING]
> systemd (`journalctl`), Docker, Kubernetes and CI runners may keep stdout. Where they do, configure a fixed token instead.

## `config` output

```sh
LOCAL_REGISTRY_MAX_VERSION_FILES=50 local-registry config --config /etc/local-registry/config.yaml --staging-ttl 48h
```

```
SETTING                 VALUE                               SOURCE
config                  /etc/local-registry/config.yaml     flag
asset-path              /srv/registry                       config file
address                 localhost                           default
port                    8443                                config file
tls-cert                -                                   default
tls-key                 -                                   default
max-upload-mb           200                                 default
max-version-mb          2048                                default
max-version-files       50                                  env LOCAL_REGISTRY_MAX_VERSION_FILES
max-staging-mb          10240                               default
min-free-mb             1024                                default
staging-ttl             48h0m0s                             flag
audit-log               /srv/registry/bin.local/audit.log   default
public-url              https://registry.corp.example        config file
disable-generate-token  true                                default
upload-token            set (token_id e2186dbdb1bb)         config file
debug                   false                               default
anonymous-read          true                                default
storage-type            disk                                default
storage-staging         local                               default
storage-bucket          -                                   default
storage-prefix          -                                   default
storage-cache-ttl       5m0s                                default
storage-downloads       proxy                               default
storage-signed-url-ttl  5m0s                                default
storage-s3-region       -                                   default
storage-s3-endpoint     -                                   default
storage-s3-public-endpoint -                                default
storage-s3-path-style   false                               default
disable-ui              false                               default
ui.enable               true                                default
ui.host                 localhost                           default
ui.port                 3000                                default
ui.base-path            /                                   default
ui.public-url           -                                   default
ui.api-url              -                                   default
cors.allowed-origins    -                                   default
auth.type               token                               default
mode                    server-only                         this binary holds no web interface
```

`-` means empty. The last line, `mode`, says whether the web interface starts (`with-ui`) or not (`server-only`), and why. In the `-ui` build, `ui.public-url`, `ui.api-url` and `cors.allowed-origins` show the values computed from the defaults. `upload-token` reads `not set: upload disabled`, `set (token_id …)`, `generated at startup, printed on stdout only`, or `set (token_id …); generation skipped`. The token itself is never printed. Its source may read `config file (auth.token.value)`. With `auth.type: basic`, `auth.basic.users` lists the user names (`2: alice, bob`) and `auth.basic.file` the users file. With an `auth.oauth2` section, one line per issuer: `auth.oauth2.issuers[<name>]` with its issuer URL, audiences, where its keys come from and its algorithms; with a `login` block, a line `auth.oauth2.issuers[<name>].login` with its client id, whether the redirect (and its callback) and the self-login are on, and its scopes, never its secret. A section `auth.oidc` shows `set, not read: configure the login of an issuer in auth.oauth2.issuers[].login`, a section `auth.ldap` `set, not read: not implemented yet`. No password is printed.

## Configuration errors

Any error stops the program before it starts, with exit code `2`, `Error: <message>` and `Run '<command> --help' for usage.` on stderr.

| Message | Cause |
| --- | --- |
| `asset-path is required (--asset-path, LOCAL_REGISTRY_ASSET_PATH or asset-path in the config file)` | No asset path. |
| `asset-path <dir> is not an existing directory` | Missing directory, or a file. |
| `<setting>: environment variable <X> is not set` | A path uses an unset variable. |
| `<setting>: <path>: only ~ and ~/ are expanded, not ~user` | `~user` is not supported. |
| `port <n> is out of range 0-65535` | Invalid port. |
| `tls-cert and tls-key go together` | Only one of the two is set. |
| `<setting> cannot be negative` | A negative quota. |
| `staging-ttl must be 0 or at least 1h0m0s` | The purge could delete an upload still running: uploads may last 30 minutes. |
| `upload-session-ttl must be 0 or at least 1h0m0s: a part may take 30 min` | A piece may take up to 30 minutes: a shorter delay could delete an upload still running. |
| `upload-part-mb must be at least 1` (same for `max-chunked-upload-mb`, `max-upload-sessions`) | Use a value of 1 or more. |
| `audit-log <file> would be downloadable: put it outside bin.local/assets and assets` | Audit log inside a public tree. |
| `public-url "<url>" must be an http or https URL with no user, query or fragment, such as https://registry.corp.example` | Invalid `--public-url`. |
| `<setting>: "<value>" is not a whole number` | Unparsable number from the environment or the file. |
| `staging-ttl: "<value>" is not a duration such as 90m or 24h` | Unparsable duration. |
| `disable-generate-token: "<value>" is not true or false` | Unparsable boolean. |
| `storage-type "<value>" is not supported yet: use disk or s3` | Only `disk` and `s3` exist for now. |
| `storage-type s3 needs storage-bucket` | Set the bucket. |
| `storage-bucket, storage-prefix and storage-s3-* need storage-type s3` | Without `storage-type: s3`, the versions would go to the disk. |
| `storage-s3-endpoint "<value>" must be an http or https URL, …` | Write the scheme, such as `http://minio:9000`. |
| `storage-downloads=redirect needs storage-type s3: …` | The disk cannot sign URLs: keep `proxy`. |
| `storage-signed-url-ttl must be between 1m and 168h, …` | S3 signs URLs for 7 days at most. |
| `storage-staging must be local or remote, not "<value>"` | Unknown staging. |
| `storage-staging=remote needs an object storage: with storage-type disk, use local` | A remote staging on the disk would be the asset path itself. |
| `ui.port <n> is out of range 1-65535` | Invalid interface port. |
| `ui.port <n> is the port of the API: choose another one` | The interface and the API cannot share a port. |
| `ui.base-path: "<path>" must be a path such as /registry: …` | A space, an accent, `?`, `#`, an empty segment (`a//b`), `.` or `..`. |
| `ui.public-url: "<url>" must be an origin such as https://ui.example.com: …` | Write the scheme and the host only, no path. |
| `ui.api-url "<url>" must be an http or https URL with no user, query or fragment, …` | Invalid API address. |
| `cors.allowed-origins: "<origin>" must be an origin such as https://ui.example.com: …` | `*`, a path, or a missing scheme. |
| `config file <file>: unknown setting "<key>"` | Unknown key in the file. |
| `upload-token and auth.token.value are both set in the configuration file: keep auth.token.value` | Two tokens in the same file. |
| `auth: <reason>` | An invalid `auth` section: an unknown key (such as `password_hash` in a user), `auth.type "<x>"` unknown or `not implemented yet`, `basic: no user configured`, `user "<name>" is defined twice`, `username "<name>" contains ':'`, `the password of user "<name>" is not standard base64`, `unknown permission "<x>"`, or a users file missing, unreadable or of unknown extension. |
| `auth.type oauth2 needs auth.oauth2.issuers`, `auth.oauth2.issuers[<name>]…: <reason>` | An invalid issuer: missing `audience`, `issuer` used twice, plain http to another host than `localhost`, an algorithm such as `HS256`, `jwks-url` and `public-key-file` together, a `permissions` entry granting nothing. Every problem is listed at once. |
| `auth.type oidc needs a login block on one issuer of auth.oauth2.issuers`, `auth.type oidc needs login sessions: set auth.session.enable: true`, `auth.oauth2.issuers[].login is read with auth.type oidc only …`, `auth.oauth2.issuers[<name>].login…: <reason>` | An invalid login: missing `client-id` or `client-secret`, a `client-id` missing from the `audience`, `redirect` and `self-login` both off, a redirect login without `public-url` nor `redirect-url`, a callback in plain http to another host than `localhost`. |
| `anonymous-read=false needs credentials to read with: …` | Nobody could read: set a token, Basic users or OAuth2 issuers. |
| `config file <file>: <reason>` | File missing, unreadable, or invalid YAML. |
| `unknown flag: --<x>`, `unexpected argument "<x>" for "local-registry serve"`, `unknown command "<x>" for "local-registry"` | Command-line error. |

## HTTPS

With `--tls-cert` and `--tls-key`, the server speaks HTTPS only: TLS 1.2 or later, HTTP/2. A plain HTTP request gets `400 Client sent an HTTP request to an HTTPS server.` The certificate is loaded at startup; an invalid pair exits with code `1` (`Error: loading TLS certificate: …`). Restart the server to change it. See [Security](../operations/security.md).

## Output

At startup, on stdout:

```
           ▗▄██▄▖
       ▗▄▟████████▙▄▖
    ▄▄████████████████▄▄
▗▄▟██████████████████████▙▄▖
▄▛▀██████████████████████▀▜▄
███▙▄▀▜██████████████▛▀▄▞▀ ▐
███████▄▞▀████████▀▚▄▀▘    ▐
██████████▙▄▀▜▛▀▄▞▀  ▄▟▄▖  ▐    Local Registry
█████████████▌▐▀ ▗▄█████▀▄ ▐    Self-hosted registry
█████████████▌▐  ▙▄▀█▀▄▟██ ▐
█████████████▌▐  ███▐█████ ▐
█████████████▌▐  ███▐████▛ ▐
▝▀▜██████████▌▐  ▀▜█▐█▀▘▄▖▀▘
    ▝▀███████▌▐     ▗▄▀▘
        ▀▜███▌▐  ▄▞▀
           ▝▀▌▐▀▘

Listen      : https://0.0.0.0:8443
Start At    : 2026-10-10 10:56:12.091998 +0200 CEST m=+0.003639167
Assets Path : /srv/registry
```

In a terminal, the logo is in colours; it is plain text when standard output is not a terminal (`docker logs`, a file, a pipe), when `NO_COLOR` is set, or when `TERM` is `dumb`.

`Listen` shows the actual scheme and bound address. Then one line per request on stderr:

```
2026/10/10 10:56:15 INFO request method=PUT path=/bridge/artifacts/v1.4.2/files/metadata.json status=201 bytes=112 duration=6.7ms remote=10.0.4.12
```

`remote` is the TCP peer. `forwarded_for` is added when the request carries `X-Forwarded-For`, as sent: it is not trusted. A failed request adds a `WARN` (4xx) or `ERROR` (5xx) line with the exact cause; the client only gets the message documented for the route.

## Exit codes

| Situation | Exit code |
| --- | --- |
| `SIGINT` or `SIGTERM`: stop accepting connections, give running requests 10 s, stop | `0` |
| Running requests still busy after 10 s at shutdown (`Error: context deadline exceeded`) | `1` |
| Port in use, bad address, invalid TLS pair, audit log that cannot be opened | `1` |
| Command or configuration error | `2` |

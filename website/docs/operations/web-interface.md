---
title: Web interface
description: Run the registry with its web interface on a second port, or the API alone, and let an interface deployed elsewhere read the API.
sidebar_label: Web interface
---

In the browser, you can search for a product, open a version and read its notes. You can also download its files.

To publish a version, use `localrectl` or the API.

## Two builds of the server

| Build | Binary and image | What runs |
| --- | --- | --- |
| **With the interface** (`-ui`) | `local-registry-ui_<version>_<os>_<arch>`, image `local-registry:<version>-ui` | The API on port `8077` and the interface on port `3000`, from one binary. |
| **Server only** | `local-registry_<version>_<os>_<arch>`, image `local-registry:<version>` | The API alone. Deploy an interface elsewhere if you need one, for example one interface for several servers. |

Choose the `-ui` binary to start the interface with the server. It is already included in the program.

The server-only binary provides the API. Both use the same settings.

At startup, the server tells which mode it runs in, and why:

```
INFO web interface on url=http://localhost:3000 api=http://localhost:8077 cors=[http://localhost:3000]
INFO web interface off: API only reason="this binary holds no web interface" cors=[]
```

To find the running mode, run `local-registry config`. The last line shows `with-ui` or `server-only`.

A server-only binary never fails because of the interface settings: it ignores them and serves the API.

## Run the build with the interface

```sh
local-registry serve --asset-path /srv/registry   # from the local-registry-ui archive
# API:       http://localhost:8077
# Interface: http://localhost:3000
```

```sh
docker run -d -p 8077:8077 -p 3000:3000 -v registry-data:/data \
  ghcr.io/nivekalara237/local-registry:<version>-ui
```

The interface and the API are two origins for the browser (two ports): the interface reads the API from another origin. The server allows that by default for its own interface (see [CORS](#cors)).

## Settings

The interface settings are only read from the [configuration file](../reference/cli.md#configuration-file), under `ui`. Only turning it off has a flag.

```yaml
ui:
  enable: true                            # default true
  host: 0.0.0.0                           # default: address
  port: 3000                              # default 3000
  base-path: /                            # default /: the VITE_BASE_PATH of the build
  public-url: https://ui.corp.example     # address of the interface in the browser
  api-url: https://registry.corp.example  # address of the API given to the interface
cors:
  allowed-origins:                        # browser origins allowed to read the API
    - https://ui.corp.example
```

| Setting | Default | Description |
| --- | --- | --- |
| `--disable-ui` (`LOCAL_REGISTRY_DISABLE_UI`) | `false` | `true`: the `-ui` binary serves the API only. Wins over `ui.enable`. |
| `ui.enable` | `true` | `false`: same as `--disable-ui`, from the file. |
| `ui.host` | `address` | Address the interface listens on. |
| `ui.port` | `3000` | Port of the interface, 1 to 65535, other than `port`. |
| `ui.base-path` | `/` | Path the interface is served under, such as `/registry`. It must be the base path the interface was built with (`VITE_BASE_PATH`). See [Base path](#base-path). |
| `ui.public-url` | `http://localhost:<ui.port>` (`https` with TLS) | Origin of the interface in the browser, such as `https://ui.corp.example`. The API allows it by default. Set it as soon as people reach the interface at another address than `localhost`. |
| `ui.api-url` | `public-url`, else `http://localhost:<port>` | Address of the API the interface calls, sent to it at `/config.json`. A path is allowed, such as `https://corp.example/registry`. |
| `cors.allowed-origins` | the interface's `ui.public-url` when it runs, else none | Browser origins allowed to read the API. See [CORS](#cors). |

With TLS (`tls-cert`, `tls-key`), the interface speaks HTTPS too, with the same certificate.

## Base path

By default, the interface is served at the root of its port: `http://localhost:3000/`. `ui.base-path` serves it under a path instead, such as `http://localhost:3000/registry/`. This is useful behind a reverse proxy that publishes the interface under a path of an existing site, such as `https://tools.corp.example/registry/`.

**The base path is decided when the interface is built.** Its page loads its scripts and styles from the base path it was built with: the `VITE_BASE_PATH` variable of the localreui build. `ui.base-path` must be that same value:

| The interface was built with | Set |
| --- | --- |
| no `VITE_BASE_PATH`, or `/` (the official releases) | nothing: `ui.base-path` stays `/` |
| `VITE_BASE_PATH=registry` | `ui.base-path: /registry` |
| `VITE_BASE_PATH=tools/registry` | `ui.base-path: /tools/registry` |

`registry`, `/registry` and `/registry/` are the same value. A base path is made of segments of letters, digits, `.`, `_`, `~` and `-`, separated by `/`; `.` and `..` are refused.

With a base path:

| Request | Answer |
| --- | --- |
| `/registry/…` | The interface, as at the root without a base path. |
| `/registry` and `/` | A redirection (`301`) to `/registry/`. |
| any other path | `404`. |
| `/healthz` and `/config.json` | Answered at the root **and** under the base path: probes and the interface find them in both places. |

**If the two do not match**, the browser asks for files where the server has none, receives the page instead, and refuses it: the page stays blank, and the browser console shows errors such as `Refused to apply style … because its MIME type ('text/html') is not a supported stylesheet MIME type`. The server detects it at startup and writes a warning that lists the files it cannot find:

```
WARN the web interface was built for another base path than ui.base-path: set ui.base-path to the VITE_BASE_PATH of its build ui.base-path=/ "not found"="[/ui/assets/index-Dt7kVvAb.css /ui/theme.js]"
```

Here the interface was built with `VITE_BASE_PATH=ui`: set `ui.base-path: /ui`, or use an interface built for the root.

`ui.public-url` stays an origin, without the base path: it is what the API allows for CORS. The startup log shows the full address of the interface, base path included.

**Behind a reverse proxy.** Set the addresses the browser sees:

```yaml
public-url: https://registry.corp.example
ui:
  public-url: https://ui.corp.example
  api-url: https://registry.corp.example
```

## CORS

A page can read an API from another origin only if the API allows it. The server sends the CORS headers to the origins of `cors.allowed-origins`:

- **`-ui` build, without `cors.allowed-origins`:** the API allows its own interface, `ui.public-url`.
- **Server only, without `cors.allowed-origins`:** no origin is allowed.
- **With `cors.allowed-origins`:** exactly these origins. Add the interface's own origin to the list if it must keep working. `allowed-origins: []` allows none.

Without login sessions, only reads are allowed from a browser: `GET` and `HEAD`, without cookies. A page may send an `Authorization` header, to read a server started with `--anonymous-read=false` or to call `/whoami`, and may read `WWW-Authenticate` on a `401`. The upload and publish routes never get the CORS headers, so a web page cannot publish, even with a token. With [login sessions](./security.md#login-sessions), these origins may also log in, send the session cookie, write with it and its anti-CSRF token (see [Writes with the cookie](./security.md#writes-with-the-cookie)), and submit the [logout at the provider](./authentication.md#log-out-at-the-provider). `*` is refused: each origin is written in full, such as `https://ui.corp.example`, without a path.

**An interface deployed elsewhere,** for a server-only build:

```yaml
cors:
  allowed-origins:
    - https://ui.corp.example
```

## What the interface server answers

| Path | Answer |
| --- | --- |
| `/healthz` | `{"status":"ok"}`: liveness probe of the interface. |
| `/config.json` | `{"apiUrl": "<ui.api-url>"}`: where the interface finds the API. |
| `/assets/<file>` | A file of the interface, cached for a year: its name changes with its content. A missing file answers `404`. |
| any other path | The page of the interface, which shows the right screen for the path. |

With a base path, every path but `/healthz` and `/config.json` is under it, such as `/registry/assets/<file>`. See [Base path](#base-path).

Only `GET` and `HEAD` are allowed. Each answer carries a `Content-Security-Policy` that only allows the interface's own files, and requests and forms to `ui.api-url` (the [logout at the provider](./authentication.md#log-out-at-the-provider) is a form posted to the API).

## Probes

Each server has its own `/healthz`: `http://<host>:8077/healthz` for the API and `http://<host>:3000/healthz` for the interface. If one of the two servers fails, the other stops too, and the process exits with code `1`.

The `local-registry:<version>-ui` image checks both. If you change `ui.port`, or turn the interface off with `ui.enable: false`, give the container its own health check. `LOCAL_REGISTRY_DISABLE_UI=true` is taken into account.

## Related

- [Configuration](../reference/cli.md)
- [Security](./security.md)
- [Install](./install.md)

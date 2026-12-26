---
title: Monitoring
description: Health check, startup output, request logs, exit codes and timeouts of the server.
---

To check whether Local Registry responds, call `/healthz`.

To understand what happens while it runs, consult the request logs. Exit codes also indicate why the process stopped. This page explains how to read them. The server has no metrics endpoint. Use request logs and the [audit log](audit-log.md) for metrics.

## Health check

```sh
curl -fsS http://localhost:8077/healthz
```

```json
{
  "status": "ok"
}
```

`/healthz` answers `200` as soon as the server accepts requests. It needs no token, even with `--anonymous-read=false`, and reads nothing on disk. `/livez` gives the same answer, under the name Kubernetes uses. Use it as the liveness and readiness probe, the Docker `HEALTHCHECK` (built into the image), or the load balancer check. The [web interface](./web-interface.md) has its own `/healthz` on its port (`3000`); a request of the interface that succeeds (its files, its probe) is logged at the debug level only.

A successful probe writes no request log line, so a probe every second does not flood the logs. It shows with `--debug`, and a failed probe is always logged.

It does not check the disk. Watch free space separately (see [What to alert on](#what-to-alert-on)).

## Startup output

On startup, the server prints a banner on standard output:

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

Listen      : http://127.0.0.1:8077
Start At    : 2026-10-18 10:56:12.091998 +0200 CEST m=+0.003639167
Assets Path : /srv/registry
```

In a terminal, the logo is in colours; it is plain text when standard output is not a terminal (`docker logs`, a file, a pipe), when `NO_COLOR` is set, or when `TERM` is `dumb`.

`Listen` shows the scheme and the address actually bound: with `--port 0`, the port the system picked.

Warnings go to standard error before the banner:

| Line | Meaning |
| --- | --- |
| `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled` | Read-only server. Expected for a mirror, a mistake otherwise. |
| `warning: upload is enabled on … without TLS: the token travels in clear text …` | Upload on a network address without TLS in the server. Fine behind a TLS proxy only. |
| `warning: <file> holds the upload token but is readable by other users …` | `chmod 600` the configuration file. |
| `WARN upload token generation skipped: a token is already configured …` | `--disable-generate-token=false` with a configured token: the configured one stays in use. |

## Request logs

The server writes one line per request on standard error:

```
2026/10/18 10:56:15 INFO request method=PUT path=/billing-api/artifacts/v2.4.0/files/metadata.json status=201 bytes=112 duration=6.7ms remote=10.0.4.12
```

| Field | Content |
| --- | --- |
| `method`, `path` | The request. The query string is not logged. |
| `status` | The HTTP status sent. |
| `bytes` | Bytes of the response body. |
| `duration` | Time to serve the request. |
| `remote` | The TCP peer. |
| `forwarded_for` | `X-Forwarded-For` as sent, when present. Not verified. |

A request that fails adds a second line, `WARN` for a `4xx` and `ERROR` for a `5xx`, with the exact cause. For a `500`, this line is the only place the cause appears: the client receives `internal error`.

```
2026/10/18 10:58:02 WARN request failed method=PUT path=/billing-api/artifacts/v2.4.0/files/artifacts.json status=422 error="artifacts.json references billing-api_2.4.0_linux_amd64.tar.gz, which is not uploaded: upload every file first, artifacts.json last"
```

Other lines you may see:

| Line | Meaning |
| --- | --- |
| `INFO shutting down` | `SIGINT` or `SIGTERM` received. |
| `ERROR audit log write failed` | The audit log could not be written. The request succeeded anyway. |
| `ERROR staging purge failed` | A staged version could not be removed. |

## Debug output

`--debug` (or `LOCAL_REGISTRY_DEBUG=true`, or `debug: true` in the configuration file) adds `DEBUG` lines to standard error, between the request logs. They never reach the audit log, and the upload token, the `Authorization` header and the AWS credentials are never written. Without `--debug`, the output does not change.

Mostly useful with a bucket, the debug output shows:

- **Each storage operation**: its backend (`disk`, `s3`), keys, size, duration, and its error. A missing key reads `missing=true`, not an error. A copy inside a bucket writes a line when it starts and another when it ends.
- **The S3 details**: one `PutObject` or a multipart upload and its parts (`part=3/5`, size, duration), the multipart copies beyond 512 MiB, the aborted multipart uploads, and the messages of the AWS SDK.
- **Signed downloads**: `download redirected` with the key, size and ttl; never the signed URL. The request log shows the `302`, with `bytes=0`.
- **A file hashed again** at publication, when the storage does not know its SHA-256 (the disk, or an object without its `x-amz-meta-sha256`): its progress, then `sha256 computed` with its size and duration.
- **The upload and publish steps**: the wait for the upload lock, the staged file, the checks, the promotion and its duration, the purge.
- **The progress of each transfer**: the request body (`client` to `disk`), its sending to the bucket (`disk` to `s3`), the publication from a local staging, and the downloads (`s3` or `disk` to `client`). A file of 8 MiB or more gets a line every 5 seconds; every file gets a last line with its size, duration and rate, or where it stopped.

```
DEBUG [client:===================>          :disk]  66%  200.0MiB/300.0MiB  40.0MiB/s  5s  ETA 2s op=upload file=big/1.0.0/big.bin
DEBUG [client:==============================:disk] 100%  300.0MiB in 7s (40.0MiB/s) op=upload file=big/1.0.0/big.bin
DEBUG s3 put key=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW size=314572800 method=multipart parts=5 concurrency=4
DEBUG s3 part op=upload key=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW part=1/5 size=67108864 duration=592ms
DEBUG [disk:==============================:s3] 100%  300.0MiB in 820ms (365.7MiB/s) op=upload file=big/1.0.0/big.bin
DEBUG upload lock acquired op=upload target=big/1.0.0/big.bin waited=208ns
DEBUG storage backend=s3 op=Copy src=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW dst=bin.local/.uploads/big/1.0.0/big.bin duration=219ms
DEBUG [s3:==============>               :client]  50%  152.5MiB/300.0MiB  30.4MiB/s  5s  ETA 5s op=download file=big/1.0.0/big.bin
DEBUG [s3:==============================:client] 100% (from 50%)  150.0MiB in 5s (30.5MiB/s) op=download file=big/1.0.0/big.bin
```

A download resumed with `Range` starts at its offset: `(from 50%)`. A progress line reads the bytes taken from the source: on a plain-HTTP endpoint, the SDK reads a part once to sign it, then once to send it, so the bar can run ahead of the network by one part.

> [!WARNING]
> The debug output writes several lines per request. Turn it on to diagnose, not for good in production.

## Exit codes

| Code | When |
| --- | --- |
| `0` | Clean stop: after `SIGINT` or `SIGTERM`, every running request finished within 10 seconds. |
| `1` | The server failed: port in use, address not available, invalid TLS certificate or key, audit log that cannot be opened, or requests still running 10 seconds after the stop signal (`Error: context deadline exceeded`). |
| `2` | Command-line or configuration error. Nothing was started. See [Configuration](configuration.md). |

With systemd, `Restart=on-failure` restarts on `1` and also on `2`. A configuration error then loops: `journalctl -u local-registry` shows the message.

## Timeouts

| Timeout | Value | Scope |
| --- | --- | --- |
| Reading the request headers | 5 s | All requests. |
| Writing the response | **20 s** | All routes but upload, publish and file downloads. |
| Download inactivity | 20 s | File downloads: the delay between two chunks sent, not the whole download. |
| Reading and writing | 30 min | `PUT …/files/{name}` and `POST …/publish`. |
| Idle keep-alive connection | 60 s | All connections. |
| Graceful shutdown | 10 s | Running requests after `SIGINT` or `SIGTERM`. |

> [!NOTE]
> A download may last as long as it needs. It is cut only when no data could be sent for 20 seconds (a stalled client or storage). Clients can then resume with a `Range` request, for example `curl -C -`.

Give your supervisor more than 10 seconds to stop the process: `TimeoutStopSec=15` for systemd, `terminationGracePeriodSeconds: 30` for Kubernetes.

## What to alert on

| Signal | Source | Why |
| --- | --- | --- |
| `/healthz` failing | Probe | The server is down. |
| Free space on the asset path below twice `min-free-mb` | Node or volume metrics | Uploads start failing with `507` below `min-free-mb`. |
| `status=5xx` in request logs | Logs | Disk or permission problems; the cause is on the `ERROR` line. |
| `ERROR audit log write failed` | Logs | The audit trail has a gap. |
| Bursts of `auth_failed` | Audit log | Someone is guessing the token, or a pipeline has an old one. |
| Many `publish_refused` | Audit log | Pipelines are broken; their staging fills up. |
| Staging size close to `max-staging-mb` | `du` on `bin.local/.uploads` | Next uploads will get `507`. |

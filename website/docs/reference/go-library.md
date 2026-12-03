---
title: Go library
description: Embed Local Registry in a Go program, or read its storage directly, with the exported API of the root package.
sidebar_label: Go library
---

The root package of the module, `github.com/nivekalara237/local-registry` (package name `local_registry`), is the server the `local-registry` binary runs, as a library. Use it to embed the registry in another Go program, to add routes of your own, or to read the storage tree (latest version, `release.json`, index) without HTTP. Everything under `internal/` is private.

```sh
go get github.com/nivekalara237/local-registry
```

## Embedding the server

```go
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	localregistry "github.com/nivekalara237/local-registry"
)

func main() {
	const publicURL = "https://registry.corp.example"

	s := localregistry.NewLocalRegistryServer(8077, "0.0.0.0", "/srv/registry")
	if err := s.SetTLS("/etc/local-registry/fullchain.pem", "/etc/local-registry/privkey.pem"); err != nil { // optional
		log.Fatal(err)
	}

	audit, err := localregistry.OpenAuditLog("/var/log/local-registry/audit.log")
	if err != nil {
		log.Fatal(err)
	}
	defer audit.Close()
	s.SetAuditLog(audit)

	s.AddUploadRoutes(localregistry.UploadConfig{
		Token:          os.Getenv("LOCAL_REGISTRY_UPLOAD_TOKEN"), // empty: upload disabled (403)
		MaxVersionSize: 4 << 30,                                  // 0: default; < 0: no limit
		StagingTTL:     48 * time.Hour,
		PublicURL:      publicURL,
	})
	s.AddReleaseRoutes(publicURL)
	s.AddProductRoutes()
	s.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	s.AddRoute("/healthz", "GET", func(context.Context, ...string) any { return map[string]string{"status": "ok"} })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.ServeContext(ctx); err != nil { // nil after a clean stop
		log.Fatal(err)
	}
}
```

A new server has **no route**: register the groups you need. The binary registers all of them, plus `GET /{product}/artifacts`, `GET /{product}/artifacts/{version}` and `GET /artifacts/all`.

## Server

| Function or method | Effect |
| --- | --- |
| `NewLocalRegistryServer(port int, addr, assetPath string) *LocalRegistryServer` | A server with no route, serving the tree under `assetPath` (absolute). |
| `NewLocalRegistryServerWith(port int, addr string, l Layout) *LocalRegistryServer` | The same, on the layout `l` and its backends. See [Storage backends](#storage-backends). |
| `Layout() Layout` | The layout the routes read and write. |
| `SetTLS(certFile, keyFile string) error` | HTTPS only, TLS 1.2 or later. The pair is loaded now: a bad file fails here. |
| `TLSEnabled() bool` | Whether `SetTLS` succeeded. |
| `SetAuditLog(a *AuditLog)` | Send audit events to `a`. Without it, they go to `slog` (message `audit`). |
| `AddUploadRoutes(cfg UploadConfig)` | `PUT …/files/{name}`, `POST …/publish`, `GET …/files/{name}`. See [Upload API](./api/upload.md). |
| `AddReleaseRoutes(publicURL string)` | `POST /releases/{product}/{version}`, `POST /releases/{version}`, `GET /artifacts/metadatas/{product}`. |
| `AddProductRoutes()` | `GET /products`, `GET /products/search`, `GET /{product}/index`, `GET /{product}/releases/{version}`. |
| `AddFileRoute(uri, method, varName string)` | Serve the public file named by the path variable `varName`, as `/assets/binary` does. |
| `AddRoute(uri, method string, f func(ctx context.Context, vars ...string) any)` | A JSON route; `f` gets the request context, then the path variables in the order they appear in `uri`. |
| `AddRouteE(uri, method string, f func(ctx context.Context, vars ...string) (any, error))` | Same, with errors: an `*HTTPError` answers its status and message; `ErrNotFound` or `fs.ErrNotExist` answers `404`; any other error answers `500 internal error` and is only logged. |
| `ServeContext(ctx context.Context) error` | Bind the address (a busy port fails at once), serve until `ctx` is done, then drain requests for up to 10 s. Runs the staging purge. `nil` after a clean stop. |
| `Serve()` | `ServeContext` until `SIGINT`/`SIGTERM`; exits the process with code `1` on error. |
| `Handler() http.Handler` | The routes registered so far, without request logging nor timeouts: for `httptest`. |

## UploadConfig

| Field | Type | Meaning |
| --- | --- | --- |
| `Token` | `string` | Bearer token. Empty: upload disabled, routes answer `403`. |
| `MaxFileSize` | `int64` | Largest file, bytes. `0` or less: `DefaultMaxFileSize`. |
| `MaxVersionSize` | `int64` | Bytes staged per version. `0`: default; negative: no limit. |
| `MaxVersionFiles` | `int` | Files staged per version. `0`: default; negative: no limit. |
| `MaxStagingSize` | `int64` | Bytes staged for all versions. `0`: default; negative: no limit. |
| `MinFreeSpace` | `int64` | Disk space an upload must leave free. `0`: default; negative: no check. |
| `StagingTTL` | `time.Duration` | Purge staged versions untouched for this long. `0`: default; negative: never. |
| `PublicURL` | `string` | Address clients reach the server at; makes written download URLs absolute. |

| Constant | Value |
| --- | --- |
| `DefaultMaxFileSize` | 200 MiB |
| `DefaultMaxVersionSize` | 2 GiB |
| `DefaultMaxVersionFiles` | 100 |
| `DefaultMaxStagingSize` | 10 GiB |
| `DefaultMinFreeSpace` | 1 GiB |
| `DefaultStagingTTL` | 24 h |
| `DefaultCacheTTL` | 5 min |
| `APIVersion` | `"local-registry/v1"` |

## Reading the storage

These functions read the tree directly, as the routes do.

| Function | Returns |
| --- | --- |
| `NewLayout(assetPath string) Layout` | The tree under `assetPath`, stored on the disk. Local paths: `Root`, `AssetsDir`, `BinariesDir`, `ProductDir`, `VersionDir`, `ArtifactsFile`, `StagingDir`, `UploadsDir`, `UploadTmpDir`. Keys in the backends: `AssetsKey`, `BinariesKey`, `ProductKey`, `VersionKey`, `ArtifactsKey`, `StagingKey`, `UploadsKey`. Path and key methods refuse invalid names with an error wrapping `ErrNotFound`. |
| `LatestVersion(l Layout, product string) (string, error)` | The version `<product>/release.json` designates; `ErrNotFound` when none. |
| `ReadReleaseDocument(ctx context.Context, l Layout, product, version string) ([]byte, error)` | The `release.json` of a version, as stored; `latest` allowed. |
| `BuildIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error)` | The product's [index](./index-json.md), built from the store. |
| `ReadIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error)` | What `GET /{product}/index` answers: `<product>/index.json` while it matches the store, else `BuildIndex`. Writes nothing. |
| `ListProducts(ctx context.Context, l Layout) ([]ProductSummary, error)` | What `GET /products` answers. |
| `ListRelease(ctx context.Context, l Layout, product, version, publicURL string) (*Release, error)` | What `POST /releases/{product}/{version}` answers. |
| `ReadMetadata(l Layout, product, version string) (any, error)` | The decoded `metadata.json` of a version; `latest` or `""` for the latest. |
| `(*Asset).FindAssetPaths(dir string)`, `(*Asset).FindAssetContents(dir string)` | The catalogue scan of `GET /artifacts/all`: paths, or contents. |
| `(*Asset).FindAssetPathsIn(ctx, b Backend, prefix string)`, `(*Asset).FindAssetContentsIn(ctx, b Backend, prefix string)` | The same scan on the keys under `prefix` in `b`; the paths returned are keys. |

```go
ctx := context.Background()
l := localregistry.NewLayout("/srv/registry")
v, err := localregistry.LatestVersion(l, "bridge")
if errors.Is(err, localregistry.ErrNotFound) {
	// no latest version
}
raw, err := localregistry.ReadReleaseDocument(ctx, l, "bridge", v)
var doc localregistry.ReleaseDocument
err = json.Unmarshal(raw, &doc)
```

## Storage backends

A `Layout` keeps two backends: the **store** holds the published versions, the **staging** backend holds the uploaded files waiting for their publication. Request bodies always stream to `UploadTmpDir`, on the asset path, before they reach the staging backend.

| Function or method | Returns |
| --- | --- |
| `NewDiskBackend(root string) Backend` | A backend that stores its keys as files under `root`, an existing directory. Keys go through an `os.Root`: neither `..` nor a symbolic link can lead outside `root`. |
| `NewLayoutWith(assetPath string, store, staging Backend) Layout` | A layout on explicit backends. `NewLayout(p)` is `NewLayoutWith(p, d, d)`, with `d` a disk backend on `p`. |
| `NewAmazonS3Backend(ctx context.Context, cfg S3Config) (Backend, error)` | A backend on an S3 bucket: AWS S3, or a compatible store through `cfg.Endpoint`. It checks that the bucket is reachable, and with `cfg.CheckWrite` that a test object can be written and deleted; `ctx` bounds these checks. Credentials come from the default chain of the AWS SDK (`AWS_*` variables, profile, IAM role). |
| `NewDebugBackend(b Backend, name string) Backend` | `b` with each of its operations written at the debug level of `slog`, under `name` (`disk`, `s3`): the operation, its keys, the size, the duration and the error. `Rename` is kept when `b` has it. Pass the same wrapped backend as store and staging when they are one. |
| `(Layout).Store() Backend`, `(Layout).Staging() Backend` | The two backends of a layout. |
| `(Layout).WithSignedDownloads(ttl time.Duration) Layout` | The layout with its downloads redirected (`302`) to URLs of the store signed for `ttl`, between `MinSignedURLTTL` (1 min) and `MaxSignedURLTTL` (7 days), instead of streamed. No effect on a store that cannot sign (the disk). `S3Config.PublicEndpoint` sets the endpoint written in the URLs. |
| `(Layout).WithReadCache(ttl time.Duration) Layout` | The layout with the reads of an object store (product list, indexes) cached for `ttl`; `0`: not cached. `NewLayoutWith` caches for `DefaultCacheTTL` (5 min). No effect on the disk, read at each request. |

`S3Config` fields: `Bucket`; `Prefix`, prepended to every key; `Region`; `Endpoint`, empty for AWS; `PathStyle`, `true` for MinIO and some compatible stores; `CheckWrite`; `PublicEndpoint`, the endpoint written in signed URLs, empty for `Endpoint`.

A version is published by renaming its staging directory when store and staging are the same disk backend. Otherwise its files are copied (server-side within one bucket), and `release.json` is written last, so a version without it is never visible.

```go
l := localregistry.NewLayoutWith("/srv/registry",
	localregistry.NewDiskBackend("/mnt/published"), // published versions
	localregistry.NewDiskBackend("/srv/registry"),  // staging
)
s := localregistry.NewLocalRegistryServerWith(8077, "0.0.0.0", l)
```

## Types and helpers

| Name | Meaning |
| --- | --- |
| `Backend`, `S3Config` | Where a `Layout` stores its files, and the settings of an S3 backend. See [Storage backends](#storage-backends). |
| `ReleaseDocument`, `ReleaseArtifact`, `ReleaseChecksums`, `Change` | [release.json](./release-json.md). |
| `ProductIndex`, `IndexVersion`, `ProductSummary` | [index.json](./index-json.md) and `GET /products`. |
| `ProductFile`, `Owner`, `Link` | [registry.yaml](./registry-yaml.md). |
| `Release`, `ReleaseAsset` | The answer of `POST /releases/{product}/{version}`. |
| `Asset`, `AssetPath`, `AssetContents` | The catalogue of `GET /artifacts/all`. |
| `HTTPError` | An error whose status and message are sent to the client as is. |
| `AuditLog`, `OpenAuditLog(path string) (*AuditLog, error)` | The audit log: appended, file mode `0600`, directory created if needed. |
| `ErrNotFound` | Makes an `AddRouteE` handler answer `404`. |
| `ValidName(s string) bool` | The name rule of every path variable. |
| `IsPublicFile(name string) bool` | The rule of file routes: a clean path inside `bin.local/assets/` or `assets/`, with no segment starting with `.`. |
| `TokenID(token string) string` | The `token_id` of a token: the first 12 hex digits of its sha256. |

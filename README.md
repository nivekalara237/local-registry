<p align="center">
  <img alt="local-registry" src="./assets/logo-fl.svg?v=3&s=300" height="300" />
</p>

<p align="center">
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/ci.yml"><img alt="ci" src="https://github.com/nivekalara237/local-registry/actions/workflows/ci.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/tests.yml"><img alt="tests" src="https://github.com/nivekalara237/local-registry/actions/workflows/tests.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/security.yml"><img alt="security" src="https://github.com/nivekalara237/local-registry/actions/workflows/security.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/e2e.yml"><img alt="e2e" src="https://github.com/nivekalara237/local-registry/actions/workflows/e2e.yml/badge.svg" /></a>
  <a href="https://codecov.io/gh/nivekalara237/local-registry"><img alt="coverage" src="https://codecov.io/gh/nivekalara237/local-registry/graph/badge.svg?token=3UEZCSODUL" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/release.yml"><img alt="release" src="https://github.com/nivekalara237/local-registry/actions/workflows/release.yml/badge.svg" /></a>
</p>


<p align="center">
    <a href="https://github.com/nivekalara237/local-registry/releases"><img alt="latest version" src="https://img.shields.io/github/v/release/nivekalara237/local-registry?include_prereleases&sort=semver&display_name=tag&label=release" /></a>
    <a href="https://github.com/nivekalara237/local-registry/actions/workflows/docs.yml"><img alt="docs" src="https://github.com/nivekalara237/local-registry/actions/workflows/docs.yml/badge.svg" /></a>
    <a href="LICENSE"><img alt="licence" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" /></a>
</p>

<p align="center"><a href="https://docs.localregistry.dev"><b>Documentation</b></a> | <a href="README.fr.md">Français</a></p>

# local-registry

**A private release registry for your internal deliverables.** Teams publish versioned files to it (Go binaries built by [goreleaser](https://goreleaser.com), database migrations, configuration bundles, any file), and servers, scripts and pipelines download them from it over plain HTTP.

One static binary, no database: everything lives in a directory you can back up like any other.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/web-interface-en-dark.png" />
    <img alt="Catalog of the web interface: filters on the left, a search box and a card for each product" src="./assets/web-interface-en-light.png" width="900" />
  </picture>
  <br /><sub>The web interface, included in the <code>-ui</code> builds (example data).</sub>
</p>

## Why local-registry

- **No half-published releases.** A new version only becomes visible once all its files have arrived and been checked. Your servers never download an incomplete release.
- **You get exactly what was built.** Each file is checked on arrival, so a corrupted or swapped file is refused.
- **Releases never change.** Once published, a version stays as it is: what you installed yesterday is what you install today.
- **Easy for scripts and tools.** Every product and version is described in the same simple format, so finding "the latest version" or "the Linux build" takes one request. See the [`local-registry/v1` standard](SPEC.md).
- **Works with what you already use.** Publish the output of [goreleaser](https://goreleaser.com) as is, or any folder of files.
- **Simple to run.** One program, no database, files on a disk or in a bucket. Every action is logged.
- **Who are you, and what can you do?** Publishing needs credentials: an upload token, users with a password (Basic), or the tokens and logins of your identity provider (OAuth2, OIDC). With Basic and OAuth2/OIDC, access is role-based (RBAC): each user or role gets its permissions, such as read or publish. See [Authentication](#authentication).

## Quick start

Run the server:

```sh
export LOCAL_REGISTRY_UPLOAD_TOKEN="$(openssl rand -hex 32)"
docker run -d --name local-registry -p 8077:8077 \
  -v local-registry-data:/data -e LOCAL_REGISTRY_UPLOAD_TOKEN \
  nivekalara237/local-registry:latest
```

Publish a version with [localrectl](https://github.com/nivekalara237/localrectl/releases), the publishing tool: a product card and any files.

```sh
mkdir -p out && echo "hello" > out/hello.txt
printf 'apiVersion: local-registry/v1\ndisplayName: Hello\n' > registry.yaml

export LOCAL_REGISTRY_URL=http://localhost:8077
localrectl publish hello --root out --version v1.0.0 --no-semver-standard \
  --product-file registry.yaml --latest
```

Consume it:

```sh
curl -s http://localhost:8077/hello/releases/latest     # the version, its files, their sha256
curl -sO http://localhost:8077/hello/artifacts/v1.0.0/files/hello.txt
```

With goreleaser, run `goreleaser release`, then `localrectl publish <product> --goreleaser-dir dist --product-file registry.yaml --latest`.

## Documentation

The full documentation, in English and French, lives in [`website/`](website/README.md). It is a Docusaurus site, and every page also reads on GitHub.

| I want to… | Read |
| --- | --- |
| Understand the model | [Introduction](website/docs/intro.md), [Staging and publish](website/docs/concepts/staging-and-publish.md) |
| Try it in 5 minutes | [Quick start](website/docs/getting-started/quick-start.md) |
| Publish from goreleaser or from CI | [Publish with goreleaser](website/docs/guides/publish-with-goreleaser.md), [CI pipelines](website/docs/guides/ci-pipelines.md) |
| Publish files without goreleaser | [Publish plain files](website/docs/guides/publish-plain-files.md) |
| Publish large files (AI models, disk images) | [Publish large files](website/docs/guides/publish-large-files.md) |
| Install and run the server | [Install](website/docs/operations/install.md), [Configuration](website/docs/operations/configuration.md), [Security](website/docs/operations/security.md) |
| Integrate with the API | [Consume releases](website/docs/guides/consume-releases.md), [HTTP API reference](website/docs/reference/api/index.md) |
| Fix a problem | [Troubleshooting](website/docs/troubleshooting.md) |

The [`local-registry/v1` standard](SPEC.md) is the normative definition of `registry.yaml`, `release.json`, `index.json` and the publication rules, for those who build clients or tools.

## Install

### Install script (latest version)

Linux and macOS:

```sh
curl -fsSL https://get.localregistry.dev | bash -s -- --ui
```

Windows (PowerShell, no administrator rights needed):

```powershell
$env:LOCAL_REGISTRY_UI = "true"
irm https://getw.localregistry.dev | iex
```

The script finds the latest release for your system, checks its sha256, installs `local-registry` (in `/usr/local/bin`, or `%LOCALAPPDATA%\Programs\local-registry` on Windows, added to the PATH), then prints its version. Options:

| Linux and macOS | Windows | Effect |
| --- | --- | --- |
| `bash -s -- --version 1.5.2` | `$env:LOCAL_REGISTRY_VERSION = "1.5.2"` | Install this version |
| `bash -s -- --ui` | `$env:LOCAL_REGISTRY_UI = "true"` | Install the build with the [web interface](website/docs/operations/web-interface.md) |
| `bash -s -- --dir "$HOME/.local/bin"` | `$env:LOCAL_REGISTRY_INSTALL_DIR = "C:\tools"` | Install elsewhere (no `sudo` with a directory of yours) |

For example: `curl -fsSL https://get.localregistry.dev | bash -s -- --version 1.5.2 --ui`.

### Binary (any version)

Every [GitHub release](https://github.com/nivekalara237/local-registry/releases) has archives for Linux, macOS and Windows, on amd64 and arm64:

```sh
VERSION=1.5.2 OS=linux ARCH=amd64       # OS: linux, darwin or windows; ARCH: amd64 or arm64
BASE=https://github.com/nivekalara237/local-registry/releases/download/v$VERSION

curl -fsSLO "$BASE/local-registry_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -fsSLO "$BASE/local-registry_${VERSION}_checksums.txt"
sha256sum --ignore-missing -c "local-registry_${VERSION}_checksums.txt"   # macOS: shasum -a 256 -c

tar xzf "local-registry_${VERSION}_${OS}_${ARCH}.tar.gz" local-registry
sudo install -m 0755 local-registry /usr/local/bin/local-registry
```

Windows archives are `.zip` files. For the build with the web interface, replace `local-registry_` with `local-registry-ui_` in the archive name.

### Docker

Signed images for `linux/amd64` and `linux/arm64`, on GitHub Container Registry and Docker Hub:

```sh
docker run -d --name local-registry -p 8077:8077 -v local-registry-data:/data \
  ghcr.io/nivekalara237/local-registry:1.5.2
```

With the web interface on port `3000`, use the tag suffixed `-ui`:

```sh
docker run -d --name local-registry -p 8077:8077 -p 3000:3000 -v local-registry-data:/data \
  ghcr.io/nivekalara237/local-registry:1.5.2-ui
```

### Build from source (Go)

With Go 1.27 or later:

```sh
git clone https://github.com/nivekalara237/local-registry.git && cd local-registry
go build -o local-registry ./cmd
```

For the build with the web interface, fetch it first: `scripts/fetch-webapp.sh && go build -tags webapp -o local-registry ./cmd`.

[Install](website/docs/operations/install.md) covers systemd, Docker and Kubernetes.

## Storage

Published versions live on a disk or in an S3 bucket, chosen with `storage-type`. Any S3-compatible store works through `storage-s3-endpoint`. The stores marked *Planned* are not supported or tested yet:

| | Storage | Supported | Tested | Result |
| :---: | --- | :---: | --- | :---: |
| <img src="assets/storage/disk.svg" alt="" height="28" /> | **Disk** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | CI | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/amazon-s3.svg" alt="" height="28" /> | **Amazon S3** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | Manually | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/seaweedfs.png" alt="" height="28" /> | **SeaweedFS** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | CI and manually | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/minio.svg" alt="" height="28" /> | **MinIO** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | Manually | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/rustfs.svg" alt="" height="28" /> | **RustFS** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | Manually | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/garage.svg" alt="" height="28" /> | **Garage** | <img src="assets/storage/check.svg" alt="yes" height="20" /> | Manually | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/storage/azure.svg" alt="" height="28" /> | **Azure Blob Storage** | Planned | | |
| <img src="assets/storage/google-cloud-storage.svg" alt="" height="28" /> | **Google Cloud Storage** | Planned | | |
| <img src="assets/storage/oracle.svg" alt="" height="28" /> | **Oracle Object Storage** | Planned | | |
| <img src="assets/storage/alibabacloud.svg" alt="" height="28" /> | **Alibaba Cloud OSS** | Planned | | |
| <img src="assets/storage/openstack.svg" alt="" height="28" /> | **OpenStack Swift** | Planned | | |
| <img src="assets/storage/cloudflare.svg" alt="" height="28" /> | **Cloudflare R2** | Planned | | |
| <img src="assets/storage/backblaze.svg" alt="" height="28" /> | **Backblaze B2** | Planned | | |
| <img src="assets/storage/wasabi.svg" alt="" height="28" /> | **Wasabi** | Planned | | |
| <img src="assets/storage/digitalocean.svg" alt="" height="28" /> | **DigitalOcean Spaces** | Planned | | |
| <img src="assets/storage/ovh.svg" alt="" height="28" /> | **OVHcloud Object Storage** | Planned | | |
| <img src="assets/storage/scaleway.svg" alt="" height="28" /> | **Scaleway Object Storage** | Planned | | |
| <img src="assets/storage/hetzner.svg" alt="" height="28" /> | **Hetzner Object Storage** | Planned | | |

With a bucket, credentials come from the AWS chain (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, a profile or a role), and `storage-downloads: redirect` sends clients to signed URLs instead of streaming the files. See [Storage and backup](website/docs/operations/storage-and-backup.md) and [Configuration](website/docs/reference/cli.md).

## Authentication

The server answers two questions for each request: who are you (authentication), and what can you do (permissions such as `read` and `publish`). Reads are public by default; `--anonymous-read=false` asks credentials for every read. The methods can be combined: the upload token stays available for CI next to the users of Basic or of the identity provider.

| Method | Supported | Who are you? | What can you do? (RBAC) | Tested |
| | Method | Supported | Who are you? | What can you do? (RBAC) | Tested | Result |
| :------------: | --- | :---: | --- | --- | --- | :---: |
| <img src="assets/auth/token.svg" alt="" height="28" /> | **Upload token** (`Bearer`) | <img src="assets/storage/check.svg" alt="yes" height="20" /> | One shared identity, named by its `token_id` | Everything: no roles | CI | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/auth/basic.svg" alt="" height="28" /> | **Basic** (user and password) | <img src="assets/storage/check.svg" alt="yes" height="20" /> | The user name | The `scopes` of each user | CI | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/auth/oauth2.svg" alt="" height="28" /> | **OAuth2 / JWT** (`Bearer`) | <img src="assets/storage/check.svg" alt="yes" height="20" /> | The `sub` of the token, per issuer | The roles or scopes of the token, mapped to permissions; `required-claims` | CI, manually (Keycloak, Dex, Casdoor) | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/auth/oidc.svg" alt="" height="28" /> | **OIDC** (login to the web interface, logout at the provider) | <img src="assets/storage/check.svg" alt="yes" height="20" /> | The person logged in at the provider | The roles of the ID token, mapped to permissions | CI, manually (Keycloak, Dex) | <img src="assets/storage/check.svg" alt="yes" height="20" /> |
| <img src="assets/auth/ldap.svg" alt="" height="28" /> | **LDAP** | Soon | | | | |
| <img src="assets/auth/saml.svg" alt="" height="28" /> | **SAML 2.0** | Not natively | | | | |

For SAML 2.0, put a provider that turns it into OIDC in front, such as Keycloak and its identity brokering. See [Authentication](website/docs/operations/authentication.md) and [Security](website/docs/operations/security.md).

## Contributing

Issues and pull requests are welcome. Before opening a pull request:

```sh
gofmt -l . && go vet ./... && go test -race ./...
cd website && npm ci && npm run build    # when you change the documentation
```

## License

Apache License 2.0: see [LICENSE](LICENSE) and [NOTICE](NOTICE).

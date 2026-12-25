---
title: Your first GoReleaser release
description: Tutorial — build a Go project with GoReleaser and publish it to the registry, with its product card and release notes.
sidebar_label: First GoReleaser release
---

You will build the Go tool `bridge` with GoReleaser, then publish `v1.4.2` to the registry.

Users can then find its archives, checksums and release notes. This version will also be designated current.

Follow this path when your project is written in Go and already uses GoReleaser, or can adopt it. For any other kind of deliverable, follow [Publish files without GoReleaser](./first-release-files.md).

## What you need

- The registry address and its upload token. If you do not run the registry yourself, ask the person or team responsible for it. To practise on your machine, the [Quick start](./quick-start.md) runs a trial registry.
- GoReleaser 2.x and git.
- [`localrectl`](../reference/localrectl.md), the command-line client of the registry.
- curl and jq, to check the result.

## 1. Configure GoReleaser

At the project root, create `.goreleaser.yaml` with the following configuration. It includes the systems and architectures to build for:

```yaml
version: 2
project_name: bridge
builds:
  - main: ./cmd/bridge
    goos: [linux, darwin, windows]
    goarch: [amd64, arm64]
archives:
  - formats: [tar.gz]
    format_overrides:
      - goos: windows
        formats: [zip]
checksum:
  name_template: "{{ .ProjectName }}_{{ .Version }}_checksums.txt"
changelog:
  use: git
```

Nothing here is specific to the registry. The server reads what GoReleaser writes in `dist/`: the archives, the checksums file, `metadata.json`, `artifacts.json` and `CHANGELOG.md`.

## 2. Write the product card

Create `registry.yaml` next to `.goreleaser.yaml`. This file describes the product; the server requires it with every version.

```yaml
apiVersion: local-registry/v1
displayName: Bridge
description: "Sonar Bridge: bridge between SonarQube and internal tools."
license: Proprietary
owners:
  - name: Platform team
    email: platform@corp.example
links:
  - { name: source, url: "https://git.corp.example/platform/sonar-bridge" }
keywords: [sonar, cli]
```

Keep this file in Git with the code. Each published version retains the card supplied at publication.

For the other fields, see the [registry.yaml reference](../reference/registry-yaml.md).

## 3. Build the release

From the project root, tag the commit, then run GoReleaser.

The `--skip=publish,announce` options prevent GoReleaser from publishing and announcing. You will send the files to the registry in the next step.

```sh
git tag v1.4.2
goreleaser release --clean --skip=publish,announce
```

Write your commit messages as [Conventional Commits](https://www.conventionalcommits.org) (`feat: …`, `fix: …`). The server turns GoReleaser's `CHANGELOG.md` into release notes: `feat` becomes *added*, `fix` becomes *fixed*, `fix(security)` becomes *security*. See [Write release notes](../guides/write-changelog.md).

## 4. Publish

```sh
export LOCAL_REGISTRY_URL=https://registry.corp.example
export LOCAL_REGISTRY_UPLOAD_TOKEN=…   # from your secret store, never on the command line

localrectl publish bridge --goreleaser-dir dist --product-file registry.yaml \
  --changelog-file dist/CHANGELOG.md --latest
```

`localrectl` reads the files in `dist/`. It sends the files, product card and notes, then publishes the version specified in `dist/metadata.json`.

In this example, `--latest` designates `v1.4.2` as current.

> [!TIP]
> Run the command with `--dry-run` first: it shows what would be sent, sends nothing and needs no token.

If the server refuses the publication, `localrectl` prints the error and exits with code `1`. The server gives the cause, for example `bridge_1.4.2_linux_amd64.tar.gz: sha256 is … but … says …`. The uploaded files stay in staging: fix the cause and run the command again. See [Troubleshooting](../troubleshooting.md).

## 5. Check the result

```sh
curl -s https://registry.corp.example/bridge/index | jq '{latest, versions: [.versions[].version]}'
curl -s https://registry.corp.example/bridge/releases/latest | jq '.artifacts[] | {name, os, arch, sha256}'
```

The first command displays the current version and the product's versions. The second displays the files of the current version.

For each file, the description includes its platform, size, SHA-256 and download URL:

```json
{
  "name": "bridge_1.4.2_linux_amd64.tar.gz",
  "os": "linux",
  "arch": "amd64",
  "sha256": "3f1c…"
}
```

These two documents are the stable way for clients to find and verify files. See [Consume releases](../guides/consume-releases.md).

## Next steps

- Automate it: [CI pipelines](../guides/ci-pipelines.md).
- Understand what happened on the server: [Staging and publish](../concepts/staging-and-publish.md) and [Latest version](../concepts/latest.md).
- Every publishing option: [localrectl reference](../reference/localrectl.md).

---
title: What is Local Registry?
description: An open source release registry that stores versioned files, checks them and serves them over a stable HTTP API.
sidebar_label: Introduction
---

Local Registry is open source storage for files your team delivers in different versions.

For example, a team can publish database migrations or the files of a Go tool. People and systems that use these files can then find and download a version.

You can install Local Registry on your server or use your team's registry.

The examples use `https://registry.corp.example`. In commands, replace this address with your registry's address. Publishing needs the upload token set in the server configuration; reading needs no token.

On the server side, Local Registry is one static binary with no database: it stores everything in a plain directory and serves it over HTTP.

## Why use it

Releases you distribute yourself need a place that is neither a public release page nor a full artifact manager. Local Registry fills that need with three guarantees:

| Guarantee | What it means for you |
| --- | --- |
| **A version appears whole, or not at all** | Files are uploaded to a private area (staging), checked, then published in one atomic operation. A client never sees half a release. |
| **What you download is what was built** | The SHA-256 of every file is checked before publication. The checksums travel with the version. |
| **A published version never changes** | Once published, a version is immutable. Uploading to it again answers `409 Conflict`. |

To help you find files, the registry creates two documents.

- `index.json` presents the product and its versions.
- `release.json` describes a version and gives the download URLs for its files.

Their format is defined in the [`local-registry/v1` standard](./concepts/standard-v1.md).

## How it works

![localrectl uploads the files to the private staging area with the token and asks for publication; after the checks, the version joins the immutable published versions, which servers, pipelines and scripts download without a token](/img/fonctionnement-lr.gif)

1. The publishing team uploads the version's files, usually with [`localrectl`](./reference/localrectl.md).
2. It requests publication. The server checks the files and creates `release.json`.
3. The whole version becomes available. Users can browse the catalogue and download the files.

The details are in [Staging and publish](./concepts/staging-and-publish.md).

## Who this documentation is for

| You are… | Start with |
| --- | --- |
| **A developer or release engineer** who publishes versions | [Quick start](./getting-started/quick-start.md), then [Your first GoReleaser release](./getting-started/first-release-goreleaser.md) or [Publish files without GoReleaser](./getting-started/first-release-files.md) |
| **An administrator** who installs and runs the server | [Install](./operations/install.md), [Configuration](./operations/configuration.md), [Security](./operations/security.md) |
| **You use published files**, for example to check a version or prepare a deployment | [Consume releases](./guides/consume-releases.md) and the [HTTP API reference](./reference/api/index.md) |

## What it is not

Knowing the scope of Local Registry avoids surprises:

- **Not a container or package registry.** It speaks neither Docker, npm, Maven nor APT. It serves files over plain HTTP.
- **No read access control.** Everything published is readable by anyone who can reach the server. The registry must therefore stay on a private network, or behind a reverse proxy that authenticates. See [Security](./operations/security.md).
- **Not multi-node.** One server owns one storage directory. See [Limitations](./limitations.md).

> [!TIP]
> New to the vocabulary (product, version, staging, latest)? The [Glossary](./glossary.md) defines each term in one line.

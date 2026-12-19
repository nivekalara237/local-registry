---
title: The local-registry/v1 standard
description: The four documents that describe products and versions, who writes each one, and how clients rely on them.
sidebar_label: The local-registry/v1 standard
---

To choose a file, you may need to know its platform, what changed in the version or who owns the product.

The `local-registry/v1` standard describes four documents that provide this information. You write the product card. GoReleaser or your team can write the notes. The server creates the release and product descriptions.

## The four documents

| Document | Written by | Lives in | Answers |
| --- | --- | --- | --- |
| `registry.yaml` | **you**, required | each version | What is this product, who owns it, is this version deprecated? |
| `CHANGELOG.md` | GoReleaser or you, optional | each version | What changed in this version? |
| `release.json` | the server, at publish | each version | What does this version contain, for which platform, with which checksums? |
| `index.json` | the server, at each publish | the product | Which versions exist, which one is latest, what does the product card say? |

![The four documents: what you upload and what the server writes](/img/the-four-documents.svg)

Every document the server writes carries `"apiVersion": "local-registry/v1"`.

## What each one is for

**`registry.yaml`, the product card.** A short YAML file kept with the product's sources: display name, description, license, owners, links, keywords, labels, installation instructions, deprecation. Because it is uploaded with every version, the card evolves with the code and each version keeps the card it was published with. See [Write the product card](../guides/write-registry-yaml.md).

**`CHANGELOG.md`, the release notes.** Either the file GoReleaser writes from your commit messages, or one you maintain in the Keep a Changelog format. The server extracts notes typed *added*, *changed*, *deprecated*, *removed*, *fixed* or *security*. See [Write release notes](../guides/write-changelog.md).

**`release.json` describes a version.** For each file, it includes details such as its type, platform, size and download URL.

It also contains checksums, notes and publication information. The server creates it before making the version visible. Once published, it stays unchanged.

**`index.json` describes the product.** It contains the card of the current version, or the most recently published version if none is designated current.

It also lists versions and their flags. The server updates it after each product publication.

## Why it matters

| For… | The standard gives |
| --- | --- |
| **Consumers** | One stable JSON shape for every product, whatever produced it. No guessing file names, no parsing of GoReleaser internals. |
| **Portals and inventories** | Owners, links, labels and licenses for every product, from `GET /products` and `GET /{product}/index`. |
| **Security reviews** | `securityUpdates` on each version, and the SBOM and signature of each file when you publish them. |
| **Publishers** | One required file to write. With GoReleaser, everything else comes from the build; without it, it is inferred from your files. |

## Stability

`apiVersion` changes (to `local-registry/v2`) only for an incompatible change: a field removed or renamed, a type or a meaning changed. New fields, new kinds or new media types keep `v1`.

> [!IMPORTANT]
> Clients must ignore fields they do not know. That is what lets the standard grow without breaking you.

Every key of `release.json` and `index.json` is always present; an unknown value is `null`, never a missing key.

## Where to go next

- Field by field: [registry.yaml](../reference/registry-yaml.md), [release.json](../reference/release-json.md), [index.json](../reference/index-json.md), [Changelog format](../reference/changelog-format.md).
- The routes that serve these documents: [Products API](../reference/api/products.md).
- The normative text, as one file: `SPEC.md` at the root of the repository, with the JSON Schema `schema/registry.schema.json`.

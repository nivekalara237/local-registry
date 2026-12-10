---
title: Publish large files
description: Publish files of several gigabytes, such as AI models, reliably and quickly.
sidebar_label: Publish large files
---

Some files are too large to be sent in one go: AI models, disk images, datasets, video. They can weigh tens or hundreds of gigabytes. Sent in one piece, such a file takes hours, and a single network cut means starting again from zero.

Local Registry accepts these files with a **large file upload**: the file is cut into pieces, the pieces travel several at a time, and the registry puts them back together. Once the file is complete and checked, you publish the version as usual.

## What it changes for you

| | Usual upload | Large file upload |
| --- | --- | --- |
| Largest file | 200 MiB | 1 TiB |
| Speed | One transfer at a time | Several pieces at the same time |
| After a network cut | The whole file is sent again | Only the missing pieces are sent |
| Integrity | The file is checked | Each piece, then the whole file, is checked |

Nothing changes for the people who download: once published, a large file is a file like any other.

## How it works, in short

Think of a removal: instead of one truck that must arrive in one trip, the content leaves in numbered boxes, on several vans at once.

1. **The registry is told what is coming**: the name of the file and its size. It checks at once that it has room for it, so you never send for hours a file that would be refused at the end.
2. **The pieces are sent**, several at a time, in any order. Each piece is checked on arrival.
3. **The registry puts the file back together** and checks that it is exactly the original one.
4. **You publish the version**, as for any other file.

If the connection drops, the pieces already received are kept. The upload resumes with the missing ones only.

## With localrectl (recommended)

[localrectl](../reference/localrectl.md), the registry's command-line tool, does all of this for you. There is no option to add: you publish as usual, and every file of 100 MiB or more is sent as a large file upload.

```sh
localrectl publish ai-models --root ./model --version 1.0.0 --product-file registry.yaml
```

- **The transfer stopped?** Run the same command again. localrectl picks up where it left off.
- **An older registry?** localrectl notices it and sends the files the usual way.
- **To download** a large file, `localrectl download` also fetches it in several pieces at once, resumes after a cut, and checks that the file is intact.

## If you do not use localrectl

Any tool can use large file uploads: the steps are described for developers in the [Upload API](../reference/api/upload.md#large-file-upload).

## Before you start: ask your administrator

A large file needs room. The registry protects its disk with limits, set by its administrator:

- **The size of a version.** By default a version holds at most 2 GiB, and all the versions waiting to be published 10 GiB together. A 50 GiB model needs higher limits.
- **The free disk space.** The registry must have room for the whole file when the upload starts.
- **How many large uploads run at once**: 32 by default, for the whole registry.

The administrator's settings are in [Quotas and staging](../operations/quotas-and-staging.md).

## Questions

**How long is an interrupted upload kept?**
24 hours after the last piece received, by default. After that it is deleted, and the upload must start again.

**Can I cancel an upload?**
Yes. The pieces already received are deleted. With localrectl, stopping the command is enough: the registry deletes the upload on its own after 24 hours.

**Can I send `registry.yaml` or `CHANGELOG.md` this way?**
No. Those small files are always sent the usual way. localrectl does it for you.

**Can I add a file to a version already published?**
No, as for any file: a published version never changes. Publish a new version.

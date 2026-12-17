---
title: Storage and backup
description: The layout of the asset path, how to back it up and restore it, and how to remove a version safely.
---

Local Registry keeps everything as plain files: in one directory, the asset path, or in an S3 bucket. There is no database. On a disk, the server reads the files at each request; with a bucket, it keeps the product list and the indexes in memory for `storage-cache-ttl` (5 minutes by default). This page describes the layout, and the procedures that act on it directly: backup, restore, and the removal of a version.

## Supported storage

Published versions are kept on a disk, the default, or in an S3 bucket: `storage-type` chooses. Any store that speaks the S3 API can be used. The stores below are tested; those marked *Planned* are not supported or tested yet.

<div className="storage-table">

| | Storage | Supported | Tested | Result |
| :---: | --- | :---: | --- | :---: |
| ![](../../static/img/storage/disk.svg) | **Disk** | ![yes](../../static/img/storage/check.svg) | CI | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/amazon-s3.svg) | **Amazon S3** | ![yes](../../static/img/storage/check.svg) | Manually | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/seaweedfs.png) | **SeaweedFS** | ![yes](../../static/img/storage/check.svg) | CI and manually | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/minio.svg) | **MinIO** | ![yes](../../static/img/storage/check.svg) | Manually | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/rustfs.svg) | **RustFS** | ![yes](../../static/img/storage/check.svg) | Manually | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/garage.svg) | **Garage** | ![yes](../../static/img/storage/check.svg) | Manually | ![yes](../../static/img/storage/check.svg) |
| ![](../../static/img/storage/azure.svg) | **Azure Blob Storage** | Planned | | |
| ![](../../static/img/storage/google-cloud-storage.svg) | **Google Cloud Storage** | Planned | | |
| ![](../../static/img/storage/oracle.svg) | **Oracle Object Storage** | Planned | | |
| ![](../../static/img/storage/alibabacloud.svg) | **Alibaba Cloud OSS** | Planned | | |
| ![](../../static/img/storage/openstack.svg) | **OpenStack Swift** | Planned | | |
| ![](../../static/img/storage/cloudflare.svg) | **Cloudflare R2** | Planned | | |
| ![](../../static/img/storage/backblaze.svg) | **Backblaze B2** | Planned | | |
| ![](../../static/img/storage/wasabi.svg) | **Wasabi** | Planned | | |
| ![](../../static/img/storage/digitalocean.svg) | **DigitalOcean Spaces** | Planned | | |
| ![](../../static/img/storage/ovh.svg) | **OVHcloud Object Storage** | Planned | | |
| ![](../../static/img/storage/scaleway.svg) | **Scaleway Object Storage** | Planned | | |
| ![](../../static/img/storage/hetzner.svg) | **Hetzner Object Storage** | Planned | | |

</div>

With a bucket, the server signs in with the usual AWS variables, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, or with a profile or a role. Uploads wait in the bucket until they are published. Every setting is in [Settings](../reference/cli.md#settings).

### Disk

The default: nothing to set but the directory that holds everything.

```yaml
storage-type: disk
asset-path: /srv/registry
```

The rest of this page describes how this directory is organised and how to back it up.

### Amazon S3

Create a bucket, give the server a role or keys that can read and write in it, and name the bucket and its region.

```yaml
storage-type: s3
storage-bucket: my-registry
storage-s3-region: eu-west-3
```

Two optional settings: `storage-prefix: registry/` keeps everything in a folder of the bucket, and `storage-downloads: redirect` lets clients download straight from S3 instead of through the server.

### SeaweedFS

Point the server at the S3 gateway of SeaweedFS (port `8333` by default), and turn on path-style addressing.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://seaweedfs:8333
storage-s3-path-style: true
```

### MinIO

Point the server at MinIO (port `9000` by default), with path-style addressing.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://minio:9000
storage-s3-path-style: true
storage-s3-region: us-east-1
```

If clients download straight from MinIO (`storage-downloads: redirect`) and reach it at another address than the server, give that address in `storage-s3-public-endpoint`.

### RustFS

Like MinIO: point the server at RustFS (port `9000` by default), with path-style addressing.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://rustfs:9000
storage-s3-path-style: true
storage-s3-region: us-east-1
```

### Garage

Point the server at the S3 API of Garage (port `3900` by default), with path-style addressing and the region set in `garage.toml` (`s3_region`).

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://garage:3900
storage-s3-path-style: true
storage-s3-region: garage
```

A new Garage cluster needs a layout, a key and a bucket before its first use:

```sh
garage status                                  # the node ID
garage layout assign -z dc1 -c 10G <node-id>
garage layout apply --version 1
garage key create registry-key                 # the key ID and secret for the server
garage bucket create registry
garage bucket allow --read --write --owner registry --key registry-key
```

## Layout

```
/srv/registry/                               the asset path
├── bin.local/
│   ├── assets/                              public
│   │   └── binaries/<product>/
│   │       ├── release.json                 copy of the latest version's release.json: marks the latest
│   │       ├── artifacts.json               copy of the latest version's artifacts.json, when it has one
│   │       ├── index.json                   the product and its versions, rewritten at each publish
│   │       └── <version>/                   one published version, immutable
│   │           ├── registry.yaml            product card
│   │           ├── release.json             the version, as the server describes it
│   │           ├── artifacts.json           when uploaded, rewritten with download URLs
│   │           ├── artifacts.goreleaser.json   artifacts.json as uploaded
│   │           ├── metadata.json, CHANGELOG.md   when uploaded
│   │           ├── *checksums.txt           uploaded, or written by publish
│   │           └── archives, packages, files…
│   ├── .uploads/<product>/<version>/        private: staging, uploaded but not published
│   ├── .uploads-tmp/                        private: files being received
│   └── audit.log                            private, mode 0600
├── assets/binaries/<product>/<version>/     public: legacy tree, read by POST /releases
└── anything else                            private, never served
```

What each file means is described in [The local-registry/v1 standard](../concepts/standard-v1.md). How "latest" works is described in [Latest](../concepts/latest.md).

### Rules for the file system

- **Keep `bin.local/` on one file system.** Publishing renames the staging directory into `bin.local/assets/`, and received files are renamed from `.uploads-tmp/` into staging. A rename is atomic only within one file system. Do not mount `.uploads`, `.uploads-tmp` or `assets` separately.
- **One server per asset path.** The upload lock lives in the process. Two servers writing to the same directory, or a shared network volume mounted by two hosts, can interleave their publishes.
- **Files you copy by hand are visible at once.** There is no cache to clear.

## Capacity planning

Disk usage is the sum of:

- every published version, which is never removed automatically;
- the staging area, capped by `max-staging-mb`;
- the audit log, which grows with each upload.

Keep `min-free-mb` of free space at all times: uploads that would go below it are refused with `507`. See [Quotas and staging](quotas-and-staging.md).

## Backup

Published versions never change, and the files that do change (`<product>/release.json`, `<product>/artifacts.json`, `<product>/index.json`) are replaced atomically. You can back up a running server with a file-level tool.

Back up:

| Path | Why |
| --- | --- |
| `bin.local/assets/` | Every published version, and the latest marks. |
| `bin.local/audit.log`, or your `audit-log` path | The trace of every publication. |
| `assets/` | Only if you still use the legacy tree. |
| Your configuration file | Settings. It holds the token: store the copy as a secret. |

Skip `bin.local/.uploads/` and `bin.local/.uploads-tmp/`: they hold unpublished work that the publishers can resend.

```sh
# Nightly, incremental copy to a backup host
rsync -a --delete \
  --exclude 'bin.local/.uploads/' --exclude 'bin.local/.uploads-tmp/' --exclude '.tmp-*' \
  /srv/registry/ backup.example.com:/backups/local-registry/
```

For a point-in-time copy, prefer a file-system or volume snapshot (LVM, ZFS, a cloud disk snapshot, a Kubernetes `VolumeSnapshot`).

> [!TIP]
> A publish that runs during the copy is either fully in the backup or not at all for its version directory. Only the latest mark of that product may be one publish behind. Run the backup outside your release windows, or take a snapshot, if that matters to you.

## Restore

1. Stop the server.
2. Restore the backup into the asset path.
3. Give it back to the service user: `chown -R registry:registry /srv/registry` (uid `10001` for the container image).
4. Start the server, then check a product:

   ```sh
   curl -s https://registry.corp.example/products
   curl -s https://registry.corp.example/<product>/releases/latest
   ```

## Remove a published version

There is no API to delete a version, on purpose: clients may already depend on it. Prefer publishing a fixed version and making it the latest. If you must remove a version, for example after a leak:

1. Check whether it is the latest:

   ```sh
   cd /srv/registry/bin.local/assets/binaries/<product>
   jq -r .version release.json
   ```

2. If it is, first make another version the latest. See [Change the latest version](../guides/change-latest.md).
3. Remove the version directory:

   ```sh
   rm -rf /srv/registry/bin.local/assets/binaries/<product>/<version>
   ```

4. `GET /<product>/index`, `GET /products` and `GET /products/search` no longer list the version: they notice that `<product>/index.json` lists a version that is gone, and rebuild the index from the disk. The file itself is rewritten at the next publish of that product.

Do not reuse a removed version number for different content: caches and clients may still hold the old files under that name.

## Clean up after a crash

A crash can leave temporary files behind. They are ignored by every route, and you can delete them when no upload runs:

| Files | Where | Cleaned by |
| --- | --- | --- |
| `upload-*` | `bin.local/.uploads-tmp/` | The staging purge, after `staging-ttl`. |
| `.tmp-*` | `bin.local/assets/binaries/<product>/` | You, by hand. |

---
title: Stockage et sauvegarde
description: L'organisation de l'asset path, comment le sauvegarder et le restaurer, et comment retirer une version sans risque.
---

Local Registry garde tout sous forme de fichiers simples : dans un répertoire, l'asset path, ou dans un bucket S3. Il n'y a pas de base de données. Sur un disque, le serveur lit les fichiers à chaque requête ; avec un bucket, il garde la liste des produits et les index en mémoire pendant `storage-cache-ttl` (5 minutes par défaut). Cette page décrit l'organisation des fichiers, et les procédures qui agissent directement dessus : sauvegarde, restauration, et retrait d'une version.

## Stockages supportés

Les versions publiées sont gardées sur un disque, par défaut, ou dans un bucket S3 : `storage-type` choisit. Tout stockage qui parle l'API S3 peut servir. Les stockages ci-dessous sont testés ; ceux marqués *Prévu* ne sont pas encore supportés ni testés.

<div className="storage-table">

| | Stockage | Supporté | Testé | Résultat |
| :---: | --- | :---: | --- | :---: |
| ![](../../../../../static/img/storage/disk.svg) | **Disque** | ![oui](../../../../../static/img/storage/check.svg) | CI | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/amazon-s3.svg) | **Amazon S3** | ![oui](../../../../../static/img/storage/check.svg) | Manuellement | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/seaweedfs.png) | **SeaweedFS** | ![oui](../../../../../static/img/storage/check.svg) | CI et manuellement | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/minio.svg) | **MinIO** | ![oui](../../../../../static/img/storage/check.svg) | Manuellement | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/rustfs.svg) | **RustFS** | ![oui](../../../../../static/img/storage/check.svg) | Manuellement | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/garage.svg) | **Garage** | ![oui](../../../../../static/img/storage/check.svg) | Manuellement | ![oui](../../../../../static/img/storage/check.svg) |
| ![](../../../../../static/img/storage/azure.svg) | **Azure Blob Storage** | Prévu | | |
| ![](../../../../../static/img/storage/google-cloud-storage.svg) | **Google Cloud Storage** | Prévu | | |
| ![](../../../../../static/img/storage/oracle.svg) | **Oracle Object Storage** | Prévu | | |
| ![](../../../../../static/img/storage/alibabacloud.svg) | **Alibaba Cloud OSS** | Prévu | | |
| ![](../../../../../static/img/storage/openstack.svg) | **OpenStack Swift** | Prévu | | |
| ![](../../../../../static/img/storage/cloudflare.svg) | **Cloudflare R2** | Prévu | | |
| ![](../../../../../static/img/storage/backblaze.svg) | **Backblaze B2** | Prévu | | |
| ![](../../../../../static/img/storage/wasabi.svg) | **Wasabi** | Prévu | | |
| ![](../../../../../static/img/storage/digitalocean.svg) | **DigitalOcean Spaces** | Prévu | | |
| ![](../../../../../static/img/storage/ovh.svg) | **OVHcloud Object Storage** | Prévu | | |
| ![](../../../../../static/img/storage/scaleway.svg) | **Scaleway Object Storage** | Prévu | | |
| ![](../../../../../static/img/storage/hetzner.svg) | **Hetzner Object Storage** | Prévu | | |

</div>

Avec un bucket, le serveur s'identifie avec les variables AWS habituelles, `AWS_ACCESS_KEY_ID` et `AWS_SECRET_ACCESS_KEY`, ou avec un profil ou un rôle. Les uploads attendent dans le bucket jusqu'à leur publication. Tous les réglages sont dans [Réglages](../reference/cli.md#réglages).

### Disque

Le défaut : rien à régler, sinon le répertoire qui contient tout.

```yaml
storage-type: disk
asset-path: /srv/registry
```

La suite de cette page décrit l'organisation de ce répertoire et sa sauvegarde.

### Amazon S3

Créez un bucket, donnez au serveur un rôle ou des clés qui peuvent y lire et y écrire, et indiquez le bucket et sa région.

```yaml
storage-type: s3
storage-bucket: my-registry
storage-s3-region: eu-west-3
```

Deux réglages facultatifs : `storage-prefix: registry/` range tout dans un dossier du bucket, et `storage-downloads: redirect` laisse les clients télécharger directement depuis S3 plutôt qu'à travers le serveur.

### SeaweedFS

Faites pointer le serveur vers la passerelle S3 de SeaweedFS (port `8333` par défaut), avec l'adressage path-style.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://seaweedfs:8333
storage-s3-path-style: true
```

### MinIO

Faites pointer le serveur vers MinIO (port `9000` par défaut), avec l'adressage path-style.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://minio:9000
storage-s3-path-style: true
storage-s3-region: us-east-1
```

Si les clients téléchargent directement depuis MinIO (`storage-downloads: redirect`) et le joignent à une autre adresse que le serveur, indiquez cette adresse dans `storage-s3-public-endpoint`.

### RustFS

Comme MinIO : faites pointer le serveur vers RustFS (port `9000` par défaut), avec l'adressage path-style.

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://rustfs:9000
storage-s3-path-style: true
storage-s3-region: us-east-1
```

### Garage

Faites pointer le serveur vers l'API S3 de Garage (port `3900` par défaut), avec l'adressage path-style et la région réglée dans `garage.toml` (`s3_region`).

```yaml
storage-type: s3
storage-bucket: registry
storage-s3-endpoint: http://garage:3900
storage-s3-path-style: true
storage-s3-region: garage
```

Un nouveau cluster Garage a besoin d'un layout, d'une clé et d'un bucket avant sa première utilisation :

```sh
garage status                                  # l'ID du nœud
garage layout assign -z dc1 -c 10G <node-id>
garage layout apply --version 1
garage key create registry-key                 # l'ID et le secret de la clé pour le serveur
garage bucket create registry
garage bucket allow --read --write --owner registry --key registry-key
```

## Organisation

```
/srv/registry/                               l'asset path
├── bin.local/
│   ├── assets/                              public
│   │   └── binaries/<product>/
│   │       ├── release.json                 copie du release.json de la dernière version : marque la latest
│   │       ├── artifacts.json               copie de l'artifacts.json de la dernière version, s'il existe
│   │       ├── index.json                   le produit et ses versions, réécrit à chaque publication
│   │       └── <version>/                   une version publiée, immuable
│   │           ├── registry.yaml            fiche produit
│   │           ├── release.json             la version, telle que le serveur la décrit
│   │           ├── artifacts.json           si envoyé, réécrit avec les URL de téléchargement
│   │           ├── artifacts.goreleaser.json   artifacts.json tel qu'envoyé
│   │           ├── metadata.json, CHANGELOG.md   si envoyés
│   │           ├── *checksums.txt           envoyé, ou écrit par la publication
│   │           └── archives, paquets, fichiers…
│   ├── .uploads/<product>/<version>/        privé : staging, envoyé mais pas publié
│   ├── .uploads-tmp/                        privé : fichiers en cours de réception
│   └── audit.log                            privé, mode 0600
├── assets/binaries/<product>/<version>/     public : ancienne arborescence, lue par POST /releases
└── tout le reste                            privé, jamais servi
```

Le sens de chaque fichier est décrit dans [Le standard local-registry/v1](../concepts/standard-v1.md). Le fonctionnement de « latest » est décrit dans [Latest](../concepts/latest.md).

### Règles pour le système de fichiers

- **Gardez `bin.local/` sur un seul système de fichiers.** La publication renomme le répertoire de staging dans `bin.local/assets/`, et les fichiers reçus sont renommés de `.uploads-tmp/` vers le staging. Un renommage n'est atomique qu'au sein d'un même système de fichiers. Ne montez pas `.uploads`, `.uploads-tmp` ou `assets` séparément.
- **Un serveur par asset path.** Le verrou d'upload vit dans le processus. Deux serveurs qui écrivent dans le même répertoire, ou un volume réseau partagé monté par deux machines, peuvent entremêler leurs publications.
- **Les fichiers copiés à la main sont visibles tout de suite.** Il n'y a pas de cache à vider.

## Prévoir la capacité

L'occupation du disque est la somme de :

- chaque version publiée, jamais retirée automatiquement ;
- la zone de staging, plafonnée par `max-staging-mb` ;
- le journal d'audit, qui grossit à chaque upload.

Gardez en permanence `min-free-mb` d'espace libre : les uploads qui passeraient en dessous sont refusés en `507`. Consultez [Quotas et staging](quotas-and-staging.md).

## Sauvegarde

Les versions publiées ne changent jamais, et les fichiers qui changent (`<product>/release.json`, `<product>/artifacts.json`, `<product>/index.json`) sont remplacés de façon atomique. Vous pouvez sauvegarder un serveur en marche avec un outil au niveau fichier.

À sauvegarder :

| Chemin | Pourquoi |
| --- | --- |
| `bin.local/assets/` | Toutes les versions publiées, et les marques de latest. |
| `bin.local/audit.log`, ou votre chemin `audit-log` | La trace de chaque publication. |
| `assets/` | Seulement si vous utilisez encore l'ancienne arborescence. |
| Votre fichier de configuration | Les réglages. Il contient le token : stockez la copie comme un secret. |

Ignorez `bin.local/.uploads/` et `bin.local/.uploads-tmp/` : ils contiennent du travail non publié que les éditeurs peuvent renvoyer.

```sh
# Chaque nuit, copie incrémentale vers une machine de sauvegarde
rsync -a --delete \
  --exclude 'bin.local/.uploads/' --exclude 'bin.local/.uploads-tmp/' --exclude '.tmp-*' \
  /srv/registry/ backup.example.com:/backups/local-registry/
```

Pour une copie à un instant précis, préférez un instantané du système de fichiers ou du volume (LVM, ZFS, instantané de disque cloud, `VolumeSnapshot` Kubernetes).

> [!TIP]
> Une publication pendant la copie est entièrement dans la sauvegarde, ou pas du tout, pour son répertoire de version. Seule la marque de latest de ce produit peut avoir une publication de retard. Lancez la sauvegarde en dehors de vos fenêtres de release, ou prenez un instantané, si cela compte pour vous.

## Restauration

1. Arrêtez le serveur.
2. Restaurez la sauvegarde dans l'asset path.
3. Rendez-la à l'utilisateur du service : `chown -R registry:registry /srv/registry` (uid `10001` pour l'image conteneur).
4. Démarrez le serveur, puis vérifiez un produit :

   ```sh
   curl -s https://registry.corp.example/products
   curl -s https://registry.corp.example/<product>/releases/latest
   ```

## Retirer une version publiée

Il n'y a pas d'API pour supprimer une version, volontairement : des clients en dépendent peut-être déjà. Préférez publier une version corrigée et en faire la latest. Si vous devez retirer une version, par exemple après une fuite :

1. Vérifiez si c'est la latest :

   ```sh
   cd /srv/registry/bin.local/assets/binaries/<product>
   jq -r .version release.json
   ```

2. Si c'est le cas, faites d'abord d'une autre version la latest. Consultez [Changer la dernière version](../guides/change-latest.md).
3. Supprimez le répertoire de la version :

   ```sh
   rm -rf /srv/registry/bin.local/assets/binaries/<product>/<version>
   ```

4. `GET /<product>/index`, `GET /products` et `GET /products/search` ne listent plus la version : ils voient que `<product>/index.json` liste une version disparue, et reconstruisent l'index depuis le disque. Le fichier lui-même est réécrit à la prochaine publication de ce produit.

Ne réutilisez pas un numéro de version retiré pour un autre contenu : des caches et des clients peuvent encore garder les anciens fichiers sous ce nom.

## Nettoyer après un crash

Un crash peut laisser des fichiers temporaires. Toutes les routes les ignorent, et vous pouvez les supprimer quand aucun upload ne tourne :

| Fichiers | Où | Nettoyés par |
| --- | --- | --- |
| `upload-*` | `bin.local/.uploads-tmp/` | La purge du staging, après `staging-ttl`. |
| `.tmp-*` | `bin.local/assets/binaries/<product>/` | Vous, à la main. |

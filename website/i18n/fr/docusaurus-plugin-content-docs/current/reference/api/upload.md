---
title: API de dépôt
description: Déposer les fichiers d'une version en staging, puis les publier de façon atomique.
sidebar_label: Dépôt
---

Une version se publie en deux temps : déposer chaque fichier dans la zone de staging de la version, puis la publier. La publication vérifie les fichiers déposés comme un tout et rend la version visible en une seule opération ; d'ici là, rien n'est public. Le principe est expliqué dans [Staging et publication](../../concepts/staging-and-publish.md) ; le client qui le fait pour vous est [localrectl](../localrectl.md). Les fichiers de plus de 200 Mio partent en [envoi de gros fichiers](#envoi-de-gros-fichiers).

```mermaid
sequenceDiagram
  participant C as Client (CI, localrectl)
  participant S as local-registry
  C->>S: PUT …/files/registry.yaml
  C->>S: PUT …/files/NAME pour chaque fichier (X-Checksum-Sha256)
  C->>S: PUT …/files/artifacts.json (facultatif, en dernier)
  C->>S: POST …/publish?latest=true
  S-->>C: 200 {"product","version","files","latest"}
```

## Authentification

Les deux routes exigent le jeton de dépôt configuré sur le serveur (`LOCAL_REGISTRY_UPLOAD_TOKEN` ou `upload-token`), envoyé comme jeton bearer. Il est vérifié en temps constant, avant toute autre chose.

```
Authorization: Bearer <token>
```

| Situation | Réponse |
| --- | --- |
| Le serveur n'a aucun jeton configuré | `403 upload is disabled: no token configured` |
| En-tête absent, autre schéma, ou mauvais jeton | `401 invalid or missing bearer token`, avec `WWW-Authenticate: Bearer` |

Chaque tentative est enregistrée dans le [journal d'audit](../../operations/audit-log.md), refus compris ; le jeton lui-même ne l'est jamais, seulement son `token_id`.

Envoyez l'en-tête sur l'entrée standard de curl, pour que le jeton n'apparaisse pas dans la liste des processus :

```sh
auth() { printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN"; }
auth | curl -fsS -H @- …
```

## Déposer un fichier

`PUT /{product}/artifacts/{version}/files/{name}`

Envoie un fichier en flux dans la zone de staging de `<product>/<version>`. Rien n'est visible avant la publication.

| Paramètre | Où | Description |
| --- | --- | --- |
| `product` | chemin | Nom du produit. `products`, `capabilities` et `whoami` sont réservés. |
| `version` | chemin | Nom de version. `latest`, `artifacts.json`, `artifacts.goreleaser.json`, `release.json` et `index.json` sont refusés. |
| `name` | chemin | Nom du fichier publié. `artifacts.goreleaser.json`, `release.json` et `index.json` sont réservés : le serveur les écrit. |
| `Authorization` | en-tête | `Bearer <token>`. |
| `X-Checksum-Sha256` | en-tête, facultatif | sha256 attendu du corps, en hexadécimal, casse indifférente. Une différence refuse le fichier (`422`) et ne garde rien. |
| corps | — | Contenu brut du fichier (`curl -T fichier`). Pas de multipart : `curl -F` stockerait l'enveloppe multipart. |

```sh
f=billing-db-migrations_1.0.0.tar.gz
auth | curl -fsS -H @- -H "X-Checksum-Sha256: $(shasum -a 256 "$f" | cut -d' ' -f1)" \
  -T "$f" "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/files/$f"
```

`201 Created` :

```json
{
  "name": "billing-db-migrations_1.0.0.tar.gz",
  "size": 2311,
  "sha256": "6c08926d953d80ba627847e1b3eaa893e6040e239a197083f83cda85341baa00"
}
```

| Champ | Contenu |
| --- | --- |
| `name` | Nom du fichier en staging. |
| `size` | Octets reçus. |
| `sha256` | sha256 des octets reçus, en hexadécimal. |

Comportement :

- Le corps est écrit en flux dans `bin.local/.uploads-tmp/`, puis déplacé en staging une fois complet et vérifié. Un dépôt interrompu ou refusé ne laisse rien.
- Déposer à nouveau le même nom remplace le fichier en staging.
- `registry.yaml` est validé à réception (voir [registry.yaml](../registry-yaml.md)) ; `CHANGELOG.md` doit être du texte UTF-8 d'au plus 1 Mio.
- **`artifacts.json`, si vous en envoyez un, doit être déposé en dernier.** À réception, chaque fichier qu'il publie doit déjà être en staging, avec le sha256 de son `extra.Checksum`. Le déposer à nouveau le revérifie.
- La requête peut durer jusqu'à 30 minutes.

Erreurs, dans l'ordre où elles sont vérifiées :

| Statut | Message |
| --- | --- |
| `403`, `401` | Consultez [Authentification](#authentification). |
| `400` | `invalid product or version name` |
| `400` | `product name products is reserved` |
| `400` | `version name <version> is reserved` |
| `400` | `invalid file name: use [A-Za-z0-9._-] only` |
| `400` | `<name> is reserved: publishing writes it` |
| `409` | `version <product>/<version> is already published and cannot be changed` |
| `422` | `version <product>/<version> already has <n> staged files (limit <n>)` (remplacer un fichier en staging reste permis) |
| `413` | `file exceeds <bytes> bytes` |
| `413` | `version <product>/<version> would exceed its staging quota of <bytes> bytes` |
| `507` | `upload staging area is full (limit <bytes> bytes): publish or abandon pending versions` |
| `507` | `not enough free disk space on the registry` |
| `422` | `sha256 mismatch: got <actual>, X-Checksum-Sha256 says <expected>` |
| `422` | `registry.yaml: <reason>`, `registry.yaml is larger than 64 KiB` |
| `422` | `CHANGELOG.md is larger than 1 MiB`, `CHANGELOG.md is not UTF-8 text` |
| `422` | `artifacts.json …` : voir [Règles de dépôt](../upload-rules.md) |
| `500` | `internal error` (erreur disque, client déconnecté) |

Les quotas sont décrits dans [Quotas et staging](../../operations/quotas-and-staging.md) ; chaque message, avec sa cause et sa correction, est dans [Erreurs](../errors.md).

## Envoi de gros fichiers

Un gros fichier est envoyé en morceaux (*parts*), plusieurs à la fois, et reprend après une coupure. Son intérêt est expliqué dans [Publier de gros fichiers](../../guides/publish-large-files.md). [localrectl](../localrectl.md) fait tout cela de lui-même ; cette section sert à écrire un autre client. Chaque route demande le token d'upload, sauf `/capabilities`.

| Étape | Méthode et route |
| --- | --- |
| 0. Le serveur sait-il faire ? | `GET /capabilities` |
| 1. Annoncer le fichier | `POST /{product}/artifacts/{version}/uploads` |
| 2. Envoyer chaque morceau | `PUT /{product}/artifacts/{version}/uploads/{id}/parts/{n}` |
| (après une coupure) Voir les morceaux reçus | `GET /{product}/artifacts/{version}/uploads/{id}` |
| 3. Terminer : vérifier le fichier et le mettre en staging | `POST /{product}/artifacts/{version}/uploads/{id}/complete` |
| (ou) Annuler | `DELETE /{product}/artifacts/{version}/uploads/{id}` |

Déposez ensuite `registry.yaml` et publiez, comme d'habitude.

### 0. Le serveur sait-il faire ?

`GET /capabilities` → `200`

```json
{
  "uploads": {
    "sessions": true,
    "part_size": 67108864,
    "max_parts": 10000,
    "max_file_size": 1099511627776,
    "max_simple_file_size": 209715200
  },
  "downloads": {
    "ranges": true,
    "mode": "proxy"
  }
}
```

| Champ | Signification |
| --- | --- |
| `uploads.sessions` | `true` quand l'envoi de gros fichiers est possible (le serveur a un token d'upload). |
| `uploads.part_size` | Taille habituelle d'un morceau, en octets. |
| `uploads.max_parts` | Nombre maximal de morceaux pour un fichier : 10 000. |
| `uploads.max_file_size` | Plus gros fichier envoyé en morceaux, en octets. |
| `uploads.max_simple_file_size` | Plus gros fichier envoyé par `PUT …/files/{name}`, en octets. |
| `downloads.ranges` | Toujours `true` : les fichiers se téléchargent par morceaux. |
| `downloads.mode` | `proxy`, ou `redirect` quand les téléchargements vont directement au bucket. |

Un serveur plus ancien répond `404` : envoyez chaque fichier par `PUT …/files/{name}`.

### 1. Annoncer le fichier

`POST …/uploads` avec `{"name": "model.bin", "size": 53687091200}` → `201`

```json
{
  "upload_id": "QX7ZJ2N4WKLT6Y3R5BVHM8DPFA",
  "name": "model.bin",
  "size": 53687091200,
  "part_size": 67108864,
  "parts_count": 800,
  "expires_at": "2026-12-11T09:00:00Z"
}
```

Gardez `upload_id` : toutes les étapes suivantes l'utilisent. Toutes les vérifications qui pourraient refuser le fichier (nom, quotas, espace libre) ont lieu ici, avant l'envoi du moindre octet. `expires_at` est la date à laquelle l'envoi est supprimé si plus rien n'arrive ; chaque morceau reçu la repousse.

### 2. Envoyer chaque morceau

`PUT …/uploads/{id}/parts/{n}`, `n` de 1 à `parts_count`, les octets du morceau comme corps. Chaque morceau fait `part_size` octets, le dernier le reste du fichier.

| En-tête | |
| --- | --- |
| `Content-Length` | Obligatoire (curl `-T` l'envoie). |
| `X-Checksum-Sha256` | Obligatoire : le sha256 du morceau, en hexadécimal. |

→ `200 {"number": 3, "size": 67108864, "sha256": "…"}`. Les morceaux peuvent partir dans n'importe quel ordre et en même temps. Un morceau renvoyé remplace le précédent.

### Après une coupure : voir les morceaux reçus

`GET …/uploads/{id}` → `200` : les mêmes champs qu'à l'étape 1, et `parts`, les morceaux reçus (`number`, `size`, `sha256`), absent tant qu'aucun n'est arrivé. Envoyez les autres.

### 3. Terminer

`POST …/uploads/{id}/complete` avec `{"sha256": "<sha256 du fichier entier>"}` → `201`, la même réponse que `PUT …/files/{name}` :

```json
{
  "name": "model.bin",
  "size": 53687091200,
  "sha256": "…"
}
```

Le fichier est maintenant en staging. Si cette étape échoue, rien n'est perdu : envoyez les morceaux manquants, terminez à nouveau, ou annulez.

### Annuler

`DELETE …/uploads/{id}` → `204`. Les morceaux reçus sont supprimés.

### Exemple avec curl

Un morceau après l'autre, pour montrer les étapes :

```sh
reg=https://registry.corp.example/ai-models/artifacts/v1.0.0
file=model.bin

# 1. Annoncer le fichier.
size=$(wc -c < "$file" | tr -d ' ')
answer=$(auth | curl -fsS -H @- -d "{\"name\":\"$file\",\"size\":$size}" "$reg/uploads")
id=$(echo "$answer" | jq -r .upload_id)
part_size=$(echo "$answer" | jq -r .part_size)
parts=$(echo "$answer" | jq -r .parts_count)

# 2. Envoyer chaque morceau avec son sha256.
for n in $(seq 1 "$parts"); do
  dd if="$file" of=part.bin bs="$part_size" skip=$((n - 1)) count=1 2>/dev/null
  auth | curl -fsS -H @- -H "X-Checksum-Sha256: $(shasum -a 256 part.bin | cut -d' ' -f1)" \
    -T part.bin "$reg/uploads/$id/parts/$n"
done
rm part.bin

# 3. Terminer avec le sha256 du fichier entier.
auth | curl -fsS -H @- -d "{\"sha256\":\"$(shasum -a 256 "$file" | cut -d' ' -f1)\"}" \
  "$reg/uploads/$id/complete"
```

`auth` est la fonction de la section [Authentification](#authentification).

### Erreurs

Les vérifications de `PUT …/files/{name}` s'appliquent aussi : noms, version publiée, quotas, espace libre.

| Statut | Message | Signification |
| --- | --- | --- |
| `403`, `401` | Consultez [Authentification](#authentification). | |
| `400` | `invalid JSON body: …` | Le corps de l'étape 1 ou 3 n'est pas du JSON valide. |
| `400` | `size must be positive` | Étape 1 : la taille manque ou vaut zéro. |
| `413` | `file exceeds <bytes> bytes` | Étape 1 : le fichier dépasse `max-chunked-upload-mb`. |
| `422` | `<name> is sent with PUT …/files/<name>` | `registry.yaml`, `CHANGELOG.md`, `artifacts.json` et `metadata.json` partent toujours de la façon habituelle. |
| `429` | `too many upload sessions in progress` | Trop de gros envois en même temps sur le registre : terminez-en ou annulez-en. |
| `404` | `upload session not found` | `upload_id` inconnu : expiré, terminé, annulé ou d'une autre version. Recommencez à l'étape 1. |
| `400` | `part number must be between 1 and <n>` | Étape 2 : ce morceau n'existe pas. |
| `411` | `Content-Length is required: part <n> is <bytes> bytes` | Étape 2 : envoyez la taille du morceau. |
| `400` | `part <n> must be <bytes> bytes, not <bytes>` | Étape 2 : le morceau n'a pas la bonne taille. |
| `400` | `X-Checksum-Sha256 is required: the hex sha256 of the part` | Étape 2 : le sha256 du morceau manque. |
| `422` | `sha256 mismatch for part <n>: got <actual>, X-Checksum-Sha256 says <expected>` | Étape 2 : le morceau a été abîmé en route. Renvoyez-le. |
| `409` | `part <n> is being uploaded` | Ce morceau est déjà en train d'arriver, ou l'étape 3 a été appelée pendant qu'un morceau arrive. Attendez et réessayez. |
| `409` | `the upload session is being completed` | L'étape 3 est en cours : ni morceau ni annulation pendant ce temps. |
| `400` | `sha256 is required: the hex sha256 of the whole file` | Étape 3 : le sha256 manque. |
| `422` | `missing parts: 1, 4, 7` | Étape 3 : ces morceaux ne sont pas arrivés (les 50 premiers, puis `and <n> more`). Envoyez-les et terminez à nouveau. |
| `422` | `sha256 mismatch: got <actual>, the client says <expected>` | Étape 3 : le fichier rassemblé n'est pas l'original, un morceau vient d'un autre fichier. |

## Publier une version

`POST /{product}/artifacts/{version}/publish`

Vérifie les fichiers en staging de `<product>/<version>`, écrit les documents de la version, puis rend la version visible en un seul renommage. Pas de corps de requête.

| Paramètre | Où | Description |
| --- | --- | --- |
| `product`, `version` | chemin | Comme pour le dépôt. |
| `latest` | requête, facultatif | `true` : fait aussi de cette version la dernière du produit. Accepte `true`/`false`, `1`/`0`, `t`/`f`, casse indifférente. Par défaut `false`. |
| `Authorization` | en-tête | `Bearer <token>`. |

```sh
auth | curl -fsS -H @- -X POST "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/publish?latest=true"
```

`200 OK` :

```json
{
  "product": "billing-db-migrations",
  "version": "v1.0.0",
  "files": [
    "CHANGELOG.md",
    "billing-db-migrations_1.0.0.tar.gz",
    "checksums.txt",
    "registry.yaml",
    "release.json"
  ],
  "latest": true
}
```

| Champ | Contenu |
| --- | --- |
| `product`, `version` | La version publiée. |
| `files` | Tous les fichiers de la version publiée, triés, y compris ceux que le serveur a écrits (`release.json`, `artifacts.goreleaser.json`, un `checksums.txt` généré). |
| `latest` | Si la version est devenue la dernière. |

Ce qui est vérifié, puis ce qui se passe, étape par étape, est décrit dans [Règles de dépôt](../upload-rules.md). En bref : `registry.yaml` est obligatoire ; `artifacts.json`, `metadata.json` et le fichier de checksums sont facultatifs mais vérifiés s'ils sont présents ; il faut au moins un artefact. Quand une vérification échoue, rien n'est publié et le staging est conservé : corrigez le fichier, déposez-le à nouveau et rappelez la publication.

Erreurs :

| Statut | Message |
| --- | --- |
| `403`, `401` | Consultez [Authentification](#authentification). |
| `400` | `invalid product or version name`, `product name products is reserved`, `version name <version> is reserved` |
| `400` | `latest must be true or false` |
| `409` | `version <product>/<version> is already published and cannot be changed` |
| `404` | `nothing uploaded for <product>/<version>` |
| `422` | `several checksums files: <a> and <b>` |
| `422` | `registry.yaml not uploaded: every version needs its product card` |
| `422` | `<checksums>: line <n> is not "<sha256>  <name>"` |
| `422` | `<name> is not listed in <checksums>` |
| `422` | `<name>: sha256 is <actual> but <checksums> says <expected>` |
| `422` | `metadata.json is not valid JSON`, `metadata.json has neither tag nor version` |
| `422` | `metadata.json describes <tag> (version <version>), not <version>` |
| `422` | `artifacts.json …` : voir [Règles de dépôt](../upload-rules.md) |
| `422` | `<name> is uploaded but artifacts.json does not list it` |
| `422` | `no artifact to publish: upload at least one file besides registry.yaml` |
| `500` | `internal error`. Quand il survient après le renommage, la version **est** publiée ; le journal du serveur indique `version published but latest not updated` ou `version published but index.json not updated`. |

> [!WARNING]
> Une version publiée est immuable : tout `PUT` ou `publish` ultérieur pour elle répond `409`. Pour livrer un correctif, publiez une nouvelle version.

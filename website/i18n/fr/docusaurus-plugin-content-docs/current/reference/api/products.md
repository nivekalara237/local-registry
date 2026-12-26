---
title: API des produits
description: Lire les produits, leur index et le release.json de chaque version, tels que les définit le standard local-registry/v1.
sidebar_label: Produits
---

Pour retrouver une version, commencez par chercher le produit. Consultez ensuite son index pour voir ses versions.

Ces routes permettent aussi de lire la description d’une version dans `release.json`. Elles fonctionnent avec les versions publiées avec ou sans GoReleaser.

Seules les versions qui ont un `release.json` existent pour ces routes. Les versions publiées avant le standard restent disponibles par les routes [artifacts](./artifacts.md) et [historiques](./legacy.md).

## Lister les produits

`GET /products`

Cette commande renvoie les produits par nom. Un produit apparaît dans la liste s’il possède au moins une version avec `release.json`.

```sh
curl -s https://registry.corp.example/products
```

```json
[
  {
    "product": "billing-db-migrations",
    "displayName": "Billing DB migrations",
    "description": "Liquibase changelogs of the billing database.",
    "latest": "v1.0.0",
    "updatedAt": "2026-10-18T09:12:44Z"
  },
  {
    "product": "bridge",
    "displayName": "Bridge",
    "description": "Sonar Bridge: bridge between SonarQube and internal tools.",
    "latest": "v1.4.2",
    "updatedAt": "2026-10-12T08:00:00Z"
  }
]
```

| Champ | Contenu |
| --- | --- |
| `product` | Nom du produit : le segment `{product}` de toutes les URL. |
| `displayName` | Nom affiché, comme dans l'[index](../index-json.md) du produit. |
| `description` | Description de la fiche (`registry.yaml`), `""` sans fiche. |
| `latest` | Dernière version, ou `null` quand aucune version n'est la dernière. |
| `updatedAt` | `publishedAt` le plus récent du produit, UTC, RFC 3339. |

Un registre vide répond `[]`. Erreurs : `500` seulement (disque illisible).

## Rechercher des produits

`GET /products/search`

Pour limiter la liste, ajoutez des critères à la recherche. Un produit doit répondre à chacun d’eux.

Les résultats arrivent une page à la fois. Sans critère, la recherche porte sur tous les produits. Les règles sont dans le [standard](../../concepts/standard-v1.md), section 7.1 de la spécification.

| Paramètre | Dans | Description |
| --- | --- | --- |
| `q` | query | Texte cherché, sans tenir compte de la casse, dans le nom, le nom affiché, la description et les mots-clés. |
| `keyword` | query | Mot-clé que le produit doit avoir, sans tenir compte de la casse. Répétable : tous les mots-clés doivent correspondre. |
| `label` | query | Label `clé=valeur` que le produit doit avoir, à l'identique. Répétable : tous les labels doivent correspondre. |
| `owner` | query | Nom ou e-mail d'un owner, sans tenir compte de la casse. |
| `license` | query | Licence du produit, sans tenir compte de la casse, comme `Apache-2.0`. |
| `deprecated` | query | `true` ou `false` : la version courante est-elle dépréciée. |
| `prerelease` | query | `true` ou `false` : la version courante est-elle une pré-version. |
| `updatedSince` | query | `YYYY-MM-DD` : produits publiés ce jour-là (UTC) ou après. |
| `sort` | query | `product` (par défaut), `displayName` ou `updatedAt`. Préfixez par `-` pour l'ordre décroissant : `-updatedAt` liste les plus récents d'abord. |
| `limit` | query | Taille de la page, de 1 à 100. Par défaut : 25. |
| `cursor` | query | La valeur `next` de la page précédente. |

Pour les critères de recherche, le registre regarde la version désignée comme courante. Si aucune version n’est désignée, il utilise la version la plus haute.

Par exemple, une ancienne préversion ne suffit pas à faire correspondre le produit au filtre `prerelease=true` si sa version courante est stable.

```sh
curl -s "https://registry.corp.example/products/search?keyword=db&label=team=billing&sort=-updatedAt&limit=1"
```

```json
{
  "apiVersion": "local-registry/v1",
  "items": [
    {
      "product": "billing-db-migrations",
      "displayName": "Billing DB migrations",
      "description": "Liquibase changelogs of the billing database.",
      "latest": "v1.0.0",
      "updatedAt": "2026-10-18T09:12:44Z",
      "keywords": ["db", "liquibase"],
      "labels": {
        "team": "billing"
      },
      "license": "Proprietary",
      "deprecated": false
    }
  ],
  "total": 2,
  "limit": 1,
  "next": "eyJrIjoiMjAyNi0xMC0xOFQwOToxMjo0NFoiLCJwIjoiYmlsbGluZy1kYi1taWdyYXRpb25zIiwicSI6IjFhMmIzYzRkNWU2ZjcwODEifQ"
}
```

| Champ | Contenu |
| --- | --- |
| `items` | Les produits de la page : les champs de [`GET /products`](#lister-les-produits), plus `keywords`, `labels`, `license` et `deprecated` (la version courante est-elle dépréciée). |
| `total` | Nombre de produits qui correspondent, toutes pages confondues. |
| `limit` | Taille de page utilisée. |
| `next` | Curseur de la page suivante, `null` sur la dernière page. |

**Page suivante.** Lisez la valeur de `next` dans la réponse. Si elle n’est pas `null`, relancez la recherche avec cette valeur dans `cursor`. La même URL est aussi dans l'en-tête `Link: <…>; rel="next"`, absent sur la dernière page. Une page commence juste après le dernier produit de la précédente : un produit publié ou retiré entre-temps n'est ni répété ni sauté. Gardez les mêmes critères et le même `sort` d'une page à l'autre ; `limit` peut changer. Une boucle qui lit toutes les pages est dans [Consommer les versions](../../guides/consume-releases.md#rechercher-des-produits).

| Statut | Cause |
| --- | --- |
| `400` | Paramètre inconnu, valeur invalide (`limit`, `sort`, `deprecated`, `prerelease`, `label`, `updatedSince`), curseur invalide, ou curseur créé pour d'autres critères ou un autre tri. Le message liste tous les paramètres invalides. |
| `500` | Le disque est illisible. |

## Rechercher les versions d'un auteur

`GET /releases/search?publishedBy=`

Liste les versions publiées par un appelant, tous produits confondus, de la plus récente à la plus ancienne. L'interface web s'en sert pour « Mes dernières publications » : elle passe le `subject` de [`/whoami`](./index.md), ou son `tokenId` pour le jeton de dépôt.

Le registry lit `versions[*].publishedBy` dans chaque [`index.json`](../index-json.md), sans lire de `release.json`. Les versions supprimées sont exclues. Celles d'un `index.json` écrit avant la copie de `publishedBy` le sont aussi : elles apparaissent après la prochaine publication de leur produit.

| Paramètre | Dans | Description |
| --- | --- | --- |
| `publishedBy` | query | Obligatoire. Le `publishedBy` exact des versions : `basic:alice`, `oauth2:<émetteur>:<sub>`, ou le `token_id` du jeton de dépôt. Pas un préfixe. |
| `sort` | query | `-publishedAt` (par défaut, les plus récentes d'abord) ou `publishedAt`. |
| `limit` | query | Taille de page, de 1 à 100. Par défaut : 25. |
| `cursor` | query | La valeur `next` de la page précédente. |

La route est publique comme les autres lectures, et demande des identifiants avec `--anonymous-read=false`. `publishedBy` est déjà public dans chaque `release.json` ; cette route le rend seulement plus facile à lister.

```sh
curl -s "https://registry.corp.example/releases/search?publishedBy=basic:alice&limit=1"
```

```json
{
  "apiVersion": "local-registry/v1",
  "next": "eyJrIjoiMjAyNi0xMC0xOFQwOToxMjo0NFoiLCJwIjoiYmlsbGluZy1kYi1taWdyYXRpb25zIiwidiI6InYxLjAuMCIsInEiOiIxYTJiM2M0ZDVlNmY3MDgxIn0",
  "total": 3,
  "limit": 1,
  "items": [
    {
      "product": "billing-db-migrations",
      "displayName": "Billing DB migrations",
      "version": "v1.0.0",
      "publishedAt": "2026-10-18T09:12:44Z",
      "publishedBy": "basic:alice",
      "prerelease": false,
      "deprecated": false
    }
  ]
}
```

| Champ | Contenu |
| --- | --- |
| `items` | Les versions de la page. `displayName` est celui de la fiche du produit ; `deprecated` vaut `false`, `true` ou un message, comme dans `index.json`. |
| `total` | Nombre de versions qui correspondent, toutes pages confondues. |
| `limit` | Taille de page utilisée. |
| `next` | Curseur de la page suivante, `null` sur la dernière page. Aussi dans l'en-tête `Link: <…>; rel="next"`. Gardez le même `publishedBy` et le même `sort` d'une page à l'autre ; `limit` peut changer. |

`/capabilities` n'annonce pas cette route. Un serveur plus ancien répond `405` (la méthode de `POST /releases/{version}`, dépréciée), ou `404` derrière certains proxys : un client revient alors à la lecture des index lui-même.

| Statut | Cause |
| --- | --- |
| `400` | `publishedBy` absent ou vide, paramètre inconnu, `sort` ou `limit` invalide, curseur invalide, ou curseur créé pour un autre `publishedBy` ou un autre tri. Le message liste tous les paramètres invalides. |
| `401` | `--anonymous-read=false` sans identifiants valides. |
| `500` | Le disque est illisible. |

## Lire l'index d'un produit

`GET /{product}/index`

Renvoie la fiche du produit et toutes ses versions qui ont un `release.json`. Le serveur sert `<product>/index.json` tant qu'il correspond au disque, et reconstruit le document sinon : une version retirée ou un `latest` changé à la main apparaît immédiatement. Son format est décrit dans [index.json](../index-json.md).

| Paramètre | Où | Description |
| --- | --- | --- |
| `product` | chemin | Nom du produit. |

```sh
curl -s https://registry.corp.example/bridge/index
```

```json
{
  "apiVersion": "local-registry/v1",
  "product": "bridge",
  "displayName": "Bridge",
  "description": "Sonar Bridge: bridge between SonarQube and internal tools.",
  "license": "Proprietary",
  "owners": [
    {
      "name": "Platform team",
      "email": "platform@corp.example"
    }
  ],
  "links": [
    {
      "name": "source",
      "url": "https://git.corp.example/platform/sonar-bridge"
    }
  ],
  "keywords": ["sonar", "cli"],
  "labels": {
    "domain": "quality"
  },
  "install": "curl -fsSL https://registry.corp.example/bridge/artifacts/v1.4.2/files/… | tar xz\n",
  "latest": "v1.4.2",
  "updatedAt": "2026-10-12T08:00:00Z",
  "versions": [
    {
      "version": "v1.5.0-rc.1",
      "tag": "v1.5.0-rc.1",
      "publishedAt": "2026-10-12T08:00:00Z",
      "prerelease": true,
      "securityUpdates": false,
      "deprecated": false,
      "publishedBy": "e2186dbdb1bb",
      "lastUpdatedBy": null,
      "deletedAt": null,
      "deletedBy": null
    },
    {
      "version": "v1.4.2",
      "tag": "v1.4.2",
      "publishedAt": "2026-10-10T18:05:02Z",
      "prerelease": false,
      "securityUpdates": true,
      "deprecated": false,
      "publishedBy": "e2186dbdb1bb",
      "lastUpdatedBy": null,
      "deletedAt": null,
      "deletedBy": null
    }
  ]
}
```

| Statut | Cause |
| --- | --- |
| `404` | Nom de produit invalide, `products`, produit inconnu, ou aucune de ses versions n'a de `release.json`. |
| `500` | Un `release.json` sur le disque n'est pas du JSON valide, ou le disque est illisible. |

## Lire une version

`GET /{product}/releases/{version}`

Renvoie le `release.json` d'une version, tel qu'il est stocké : ses fichiers avec plateforme, taille, sha256 et URL de téléchargement, ses notes de version et son fichier de checksums. Son format est décrit dans [release.json](../release-json.md).

| Paramètre | Où | Description |
| --- | --- | --- |
| `product` | chemin | Nom du produit. |
| `version` | chemin | Version exacte, ou `latest`. |

```sh
curl -s https://registry.corp.example/bridge/releases/latest
curl -s https://registry.corp.example/billing-db-migrations/releases/v1.0.0
```

```json
{
  "apiVersion": "local-registry/v1",
  "product": "billing-db-migrations",
  "displayName": "Billing DB migrations",
  "version": "v1.0.0",
  "tag": null,
  "previousTag": null,
  "prerelease": false,
  "commit": null,
  "builtAt": null,
  "publishedAt": "2026-10-18T09:12:44Z",
  "publishedBy": "e2186dbdb1bb",
  "lastUpdatedBy": null,
  "deletedAt": null,
  "deletedBy": null,
  "deprecated": false,
  "securityUpdates": false,
  "changes": [
    {
      "kind": "added",
      "description": "orders table"
    }
  ],
  "artifacts": [
    {
      "name": "billing-db-migrations_1.0.0.tar.gz",
      "kind": "archive",
      "format": "tar.gz",
      "mediaType": "application/gzip",
      "os": null,
      "arch": null,
      "variant": null,
      "size": 2311,
      "sha256": "6c08926d953d80ba627847e1b3eaa893e6040e239a197083f83cda85341baa00",
      "url": "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/files/billing-db-migrations_1.0.0.tar.gz",
      "sbom": null,
      "signature": null,
      "certificate": null
    }
  ],
  "checksums": {
    "name": "checksums.txt",
    "url": "https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/files/checksums.txt",
    "signature": null,
    "certificate": null
  }
}
```

| Statut | Cause |
| --- | --- |
| `404` | Nom invalide, version non publiée, version sans `release.json`, ou `latest` sans dernière version. |
| `500` | Le `release.json` stocké n'est pas du JSON valide (`<product>/<version>/release.json is not valid JSON`). |

> [!NOTE]
> `GET /{product}/releases/{version}` et l'historique `POST /releases/{product}/{version}` sont deux routes distinctes : la première renvoie le document `release.json`, la seconde liste les fichiers bruts du répertoire de la version.

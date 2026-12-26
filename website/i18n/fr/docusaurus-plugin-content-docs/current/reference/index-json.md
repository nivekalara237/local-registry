---
title: index.json
description: Référence normative d'index.json, le document qui décrit un produit et toutes ses versions.
sidebar_label: index.json
---

`index.json` rassemble les informations d’un produit et la liste de ses versions.

Un catalogue peut le lire pour afficher la fiche produit et la version courante. Pour le consulter, utilisez `GET /{product}/index`. Le serveur met l’index à jour après chaque publication du produit.

Voir [API des produits](./api/products.md).

## Exemple

Dans cet exemple, `product` identifie le produit. Le champ `latest` indique sa version courante et `versions` contient la liste de ses versions.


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
  "install": "curl -fsSL https://registry.corp.example/… | tar xz\n",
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
    },
    {
      "version": "v1.4.1",
      "tag": "v1.4.1",
      "publishedAt": "2026-09-30T14:22:10Z",
      "prerelease": false,
      "securityUpdates": false,
      "deprecated": "use v1.4.2: CSV export is broken",
      "publishedBy": "e2186dbdb1bb",
      "lastUpdatedBy": null,
      "deletedAt": null,
      "deletedBy": null
    }
  ]
}
```

Toutes les clés sont toujours présentes. Les clients doivent ignorer les clés qu'ils ne connaissent pas.

## Champs

| Champ | Type | Contenu |
| --- | --- | --- |
| `apiVersion` | chaîne | Toujours `local-registry/v1`. |
| `product` | chaîne | Nom du produit. |
| `displayName` | chaîne | `displayName` du `release.json` de la version qui fournit la fiche. |
| `description`, `license`, `install` | chaîne | Tirés de la fiche ; `""` sans fiche. |
| `owners`, `links`, `keywords` | liste | Tirés de la fiche ; `[]` sans fiche. |
| `labels` | table | Tiré de la fiche ; `{}` sans fiche. |
| `latest` | chaîne ou null | La dernière version, `null` s'il n'y en a pas. |
| `updatedAt` | chaîne | Le `publishedAt` le plus récent parmi les versions, UTC, RFC 3339. |
| `versions` | liste | Toutes les versions qui ont un `release.json` (ci-dessous). |

La fiche est le `registry.yaml` de la version `latest` ; sans dernière version, c'est la fiche de la version publiée en dernier. Les champs de la fiche sont définis dans [registry.yaml](./registry-yaml.md).

Chaque entrée de `versions`, copiée du [`release.json`](./release-json.md) de la version :

| Champ | Type | Contenu |
| --- | --- | --- |
| `version` | chaîne | Nom de la version. |
| `tag` | chaîne ou null | Tag git, tiré de `metadata.json`. |
| `publishedAt` | chaîne | Date de publication, UTC, RFC 3339. |
| `prerelease` | booléen | Pré-version semver. |
| `securityUpdates` | booléen | La version a une note de version `security`. |
| `deprecated` | booléen ou chaîne | `false`, `true` ou un message. |
| `publishedBy` | chaîne | Qui a publié la version, comme dans [release.json](./release-json.md) : le `token_id` du jeton de dépôt, ou `<méthode>:<utilisateur>`. Vide dans un `index.json` écrit avant l'ajout de ce champ, jusqu'à la prochaine publication du produit. |
| `lastUpdatedBy`, `deletedAt`, `deletedBy` | null | Réservés, copiés de `release.json` : toujours `null` pour l'instant. |

## Règles

- **Quelles versions.** Seulement celles qui ont un `release.json`. Les versions publiées avant le standard ne sont pas converties : elles restent téléchargeables par les autres routes.
- **Ordre.** Les versions semver d'abord, de la plus récente à la plus ancienne selon la précédence semver (`v1.10.0` avant `v1.2.0`, `v1.0.0` avant `v1.0.0-rc.1`). Les autres noms suivent, du `publishedAt` le plus récent au plus ancien.
- **`latest`.** La `version` désignée par `<product>/release.json`, la copie qu'écrit `publish?latest=true`, à condition que cette version ait un `release.json` ; `null` sinon. Consultez [Dernière version](../concepts/latest.md).
- **Fraîcheur.** Le fichier sur disque est réécrit de façon atomique après chaque publication du produit. `GET /{product}/index`, `GET /products` et `GET /products/search` le lisent tant qu'il liste exactement les versions qui ont un `release.json` et la dernière version actuelle. Sinon, ils reconstruisent l'index depuis le disque, sans réécrire le fichier : une version retirée ou un `latest` changé à la main apparaît immédiatement.

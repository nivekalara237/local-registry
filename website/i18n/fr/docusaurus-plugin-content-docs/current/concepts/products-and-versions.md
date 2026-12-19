---
title: Produits et versions
description: Comment le registre organise ce que vous publiez — produits, versions immuables, noms et URLs.
---

Le registre classe les fichiers par produit, puis par version.

Par exemple, `bridge` est un produit. `v1.4.2` est l’une de ses versions.

## Produit

Un produit, c'est ce que vous livrez et versionnez : un outil en ligne de commande (`bridge`), un agent (`billing-agent`), des migrations de base (`billing-db-migrations`), un paquet de règles (`security-policies`).

Le produit apparaît dès la publication de sa première version. Vous n’avez donc pas à le créer à l’avance.

Son nom figure dans l’adresse, par exemple `/bridge/…`. Avec chaque version, vous envoyez une fiche produit appelée `registry.yaml`. Voir [Le standard local-registry/v1](./standard-v1.md).

## Version

Une version regroupe les fichiers d’une livraison. Son nom correspond souvent au tag Git, par exemple `v1.4.2`.

```mermaid
flowchart LR
    P["produit<br/>bridge"] --> V1["v1.4.1"]
    P --> V2["v1.4.2<br/>(latest)"]
    P --> V3["v1.5.0-rc.1<br/>(pré-version)"]
    V2 --> F1["bridge_1.4.2_linux_amd64.tar.gz"]
    V2 --> F2["bridge_1.4.2_checksums.txt"]
    V2 --> F3["release.json"]
```

Après publication, les fichiers de la version ne peuvent plus être ajoutés, remplacés ou retirés par l’API. Un nouvel envoi répond `409 Conflict`.

Pour livrer une correction, publiez une nouvelle version.

> [!NOTE]
> L'immuabilité est ce qui rend une version digne de confiance. Un déploiement qui a figé `v1.4.2` le mois dernier obtient exactement les mêmes octets aujourd'hui.

### Pré-versions

Une version dont le nom est une pré-version semver (`v1.5.0-rc.1`, `2.0.0-beta`) porte `prerelease: true` dans sa description. Le registre ne la traite pas autrement : c'est vous qui décidez si elle devient la [dernière version](./latest.md).

### Dépréciation

La fiche produit peut marquer la version qu'elle accompagne comme dépréciée, avec `deprecated: true` ou un message comme `"remplacé par bridge2"`. Le marqueur vaut pour une version : il apparaît dans son `release.json` et dans son entrée de l'index du produit.

## Noms

Les noms de produit, de version et de fichier suivent la même règle, choisie pour être sûre dans une URL et sur tout système de fichiers :

| Règle | |
| --- | --- |
| Caractères | `A–Z a–z 0–9 . _ -` uniquement |
| Interdits | `.` et `..` |
| Nom de produit réservé | `products` |
| Noms de version impossibles à publier | `latest`, `artifacts.json`, `artifacts.goreleaser.json`, `release.json`, `index.json` |

Un nom hors de ces règles répond `404` sur les routes de lecture et `400` sur les routes d'upload. En lecture, `latest` est accepté et désigne la [dernière version](./latest.md).

**Recommandé :** des produits en minuscules avec des tirets (`billing-db-migrations`), des versions en tags semver avec un `v` (`v1.4.2`). L'index trie les versions semver par précédence, la plus récente d'abord ; les autres noms suivent, de la plus récemment publiée à la plus ancienne.

## Lire une URL

Chaque route se construit avec ces noms :

```
https://registry.corp.example/bridge/artifacts/v1.4.2/files/bridge_1.4.2_linux_amd64.tar.gz
                             └─produit──┘          └version┘     └──────────nom du fichier──────────┘
```

| URL | Renvoie |
| --- | --- |
| `/products` | Tous les produits |
| `/products/search?keyword=db` | Les produits qui répondent à des critères, page par page |
| `/bridge/index` | La fiche produit et ses versions |
| `/bridge/releases/v1.4.2` | La description d'une version |
| `/bridge/releases/latest` | La description de la dernière version |
| `/bridge/artifacts/v1.4.2/files/<nom>` | Un fichier |

La liste complète est dans la [référence de l'API HTTP](../reference/api/index.md).

## Voir aussi

- [Staging et publication](./staging-and-publish.md) : comment une version naît.
- [Dernière version](./latest.md) : comment une version est désignée comme courante.

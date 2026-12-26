---
title: Publier des fichiers sans GoReleaser
description: Tutoriel — publier des migrations de base de données, ou tout ensemble de fichiers, comme un produit versionné avec ses notes de version.
sidebar_label: Première release sans GoReleaser
---

Vous allez publier des migrations Liquibase sous le nom de produit `billing-db-migrations`, en version `v1.0.0`.

Les mêmes étapes s’appliquent à des scripts SQL, des charts Helm, des fichiers de configuration ou des PDF. Vous avez besoin des fichiers et d’une fiche produit. GoReleaser n’est pas nécessaire.

## Prérequis

- L'adresse du registre et son token d'upload. Si vous n'exploitez pas le registre vous-même, demandez-les à la personne ou à l'équipe qui en est responsable. Pour vous entraîner sur votre machine, le [Démarrage rapide](./quick-start.md) lance un registre d'essai.
- [`localrectl`](../reference/localrectl.md), le client en ligne de commande du registre.
- curl et jq, pour vérifier le résultat.

Dans cet exemple, les fichiers de départ sont rangés ainsi :

```
migrations/
├── changelog-master.xml
└── changes/
    ├── 001-create-users-table.xml
    ├── 002-create-products-table.xml
    └── 003-create-orders-table.xml
```

## 1. Empaqueter les fichiers

Le registre ne conserve pas les sous-dossiers. Pour garder leur organisation, placez les migrations dans une archive.

La commande crée le dossier `out/`, puis y écrit l’archive :

```sh
mkdir -p out
tar czf out/billing-db-migrations_1.0.0.tar.gz -C migrations changelog-master.xml changes
```

> [!IMPORTANT]
> `localrectl` envoie tous les fichiers du dossier que vous lui indiquez, et échoue si ce dossier contient un sous-dossier. Réservez `out/` aux fichiers à publier, et à rien d'autre.

## 2. Écrire les notes de version

Pour ajouter des notes à la version, créez `out/CHANGELOG.md` au format [Keep a Changelog](https://keepachangelog.com).

Dans ce fichier, ajoutez une section pour `1.0.0`. Le serveur utilisera cette section lors de la publication :

```markdown
# Changelog

## [1.0.0] - 2026-10-18
### Added
- Tables users, products et orders.
### Security
- Plus de mot de passe par défaut pour le compte applicatif.
```

Les notes apparaissent dans le `release.json` de la version. Une section *Security* marque aussi la version `securityUpdates: true`, pour que les consommateurs repèrent les versions à ne pas sauter. Consultez [Écrire les notes de version](../guides/write-changelog.md).

> [!NOTE]
> Les titres de section restent en anglais (`### Added`, `### Fixed`…) : ce sont eux que le serveur reconnaît. Le texte des notes peut être en français.

## 3. Écrire la fiche produit

Créez `registry.yaml` avec les sources des migrations. Ne le placez pas dans `out/`.

Ce fichier décrit le produit. Voici la fiche de l’exemple :

```yaml
apiVersion: local-registry/v1
displayName: Migrations de la base billing
description: Changelogs Liquibase de la base de facturation.
license: Proprietary
owners:
  - name: Équipe facturation
    email: billing@corp.example
keywords: [liquibase, database, billing]
install: |
  curl -fsSL https://registry.corp.example/billing-db-migrations/artifacts/v1.0.0/files/billing-db-migrations_1.0.0.tar.gz | tar xz
  liquibase update --changelog-file=changelog-master.xml
```

`install` est du Markdown libre que les lecteurs consultent pour savoir comment utiliser ou installer le produit.

## 4. Publier

```sh
export LOCAL_REGISTRY_URL=https://registry.corp.example
export LOCAL_REGISTRY_UPLOAD_TOKEN=…   # depuis votre coffre de secrets

localrectl publish billing-db-migrations --root out --version v1.0.0 --no-semver-standard \
  --product-file migrations/registry.yaml --latest
```

Ici, aucun fichier `metadata.json` ne fournit le numéro de version. Vous le donnez donc avec `--version v1.0.0`. L’option `--no-semver-standard` autorise le préfixe `v`.

Avec `--latest`, vous désignez cette version comme version courante. `localrectl` envoie les fichiers et la fiche produit, puis demande la publication.

## 5. Ce que le serveur a fait pour vous

Exécutez cette commande pour afficher les notes, le fichier de sommes de contrôle et les fichiers de la version :

```sh
curl -s https://registry.corp.example/billing-db-migrations/releases/v1.0.0 | jq '{changes, checksums: .checksums.name, artifacts: [.artifacts[] | {name, kind, format, os}]}'
```

```json
{
  "changes": [
    {
      "kind": "added",
      "description": "Tables users, products et orders."
    },
    {
      "kind": "security",
      "description": "Plus de mot de passe par défaut pour le compte applicatif."
    }
  ],
  "checksums": "checksums.txt",
  "artifacts": [
    {
      "name": "billing-db-migrations_1.0.0.tar.gz",
      "kind": "archive",
      "format": "tar.gz",
      "os": null
    }
  ]
}
```

Trois choses se sont faites sans GoReleaser :

| Quoi | Comment |
| --- | --- |
| **Un fichier de checksums** | Vous n'en avez pas envoyé : le serveur a écrit `checksums.txt` à partir des fichiers qu'il a vérifiés. Les consommateurs contrôlent leurs téléchargements avec, comme pour toute version. |
| **Le type des fichiers** | Déduit des noms : `.tar.gz` est une *archive*, `.deb` un *package*, le reste un *file*. Un `.sig`, `.pem` ou `.sbom.json` qui porte le nom d'un autre fichier lui est rattaché. |
| **Les notes de version** | Lues dans votre `CHANGELOG.md`, section `[1.0.0]`. |

`os` et `arch` valent `null` : une migration ne dépend pas d'une plateforme. Si vos fichiers en dépendent (un outil par OS, par exemple), envoyez un `artifacts.json` qui le précise ; il peut être écrit à la main. Consultez [Publier des fichiers simples](../guides/publish-plain-files.md).

## Pour aller plus loin

- Plus de cas et d'options : [Publier des fichiers simples](../guides/publish-plain-files.md).
- Comment les contrôles et les checksums générés protègent vos consommateurs : [Intégrité](../concepts/integrity.md).
- L'automatiser : [Pipelines CI](../guides/ci-pipelines.md).

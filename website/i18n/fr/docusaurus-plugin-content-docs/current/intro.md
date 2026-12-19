---
title: Qu'est-ce que Local Registry ?
description: Un registre de versions open source qui stocke des fichiers versionnés, les vérifie et les sert par une API HTTP stable.
sidebar_label: Introduction
---

Local Registry est un espace de stockage open source pour les fichiers que votre équipe livre à différentes versions.

Par exemple, une équipe peut y publier les migrations d’une base de données ou les fichiers d’un outil Go. Les personnes et les systèmes qui utilisent ces fichiers peuvent ensuite retrouver une version et la télécharger.

Vous pouvez installer Local Registry sur votre serveur ou utiliser le registre de votre équipe.

Les exemples utilisent `https://registry.corp.example`. Dans les commandes, remplacez cette adresse par celle de votre registre. Pour publier, vous avez besoin du token d’upload défini sur le serveur. Pour consulter ou télécharger une version, aucun token n’est demandé.

Côté serveur, Local Registry est un binaire statique unique, sans base de données : il range tout dans un simple dossier et le sert en HTTP.

## Pourquoi l'utiliser

Les versions que vous distribuez vous-même ont besoin d'un emplacement qui ne soit ni une page de release publique, ni un gestionnaire d'artefacts complet. Local Registry répond à ce besoin avec trois garanties :

| Garantie | Ce que cela signifie pour vous |
| --- | --- |
| **Une version apparaît entière, ou pas du tout** | Les fichiers sont déposés dans une zone privée (le staging), vérifiés, puis publiés en une seule opération atomique. Un client ne voit jamais une version à moitié livrée. |
| **Ce que vous téléchargez est ce qui a été construit** | Le SHA-256 de chaque fichier est contrôlé avant la publication. Les checksums accompagnent la version. |
| **Une version publiée ne change jamais** | Une fois publiée, une version est immuable. Un nouvel envoi répond `409 Conflict`. |

Pour retrouver les fichiers, le registre crée deux documents.

- `index.json` présente le produit et ses versions.
- `release.json` décrit une version et indique où télécharger ses fichiers.

Leur format est défini dans le [standard `local-registry/v1`](./concepts/standard-v1.md).

## Fonctionnement

![localrectl dépose les fichiers dans le staging privé avec le token et demande la publication ; après les contrôles, la version rejoint les versions publiées immuables, que les serveurs, pipelines et scripts téléchargent sans token](/img/fonctionnement-lr.gif)

1. L’équipe qui publie envoie les fichiers de la version, généralement avec [`localrectl`](./reference/localrectl.md).
2. Elle demande la publication. Le serveur vérifie les fichiers et crée `release.json`.
3. La version entière devient disponible. Les utilisateurs peuvent consulter le catalogue et télécharger les fichiers.

Le détail est dans [Staging et publication](./concepts/staging-and-publish.md).

## À qui s'adresse cette documentation

| Vous êtes… | Commencez par |
| --- | --- |
| **Développeur ou responsable de release**, vous publiez des versions | [Démarrage rapide](./getting-started/quick-start.md), puis [Première release GoReleaser](./getting-started/first-release-goreleaser.md) ou [Publier des fichiers sans GoReleaser](./getting-started/first-release-files.md) |
| **Administrateur**, vous installez et exploitez le serveur | [Installation](./operations/install.md), [Configuration](./operations/configuration.md), [Sécurité](./operations/security.md) |
| **Vous utilisez les fichiers publiés**, par exemple pour vérifier une version ou préparer un déploiement | [Consommer les versions](./guides/consume-releases.md) et la [référence de l'API HTTP](./reference/api/index.md) |

## Ce que ce n'est pas

Connaître le périmètre de Local Registry évite les mauvaises surprises :

- **Pas un registre de conteneurs ni de paquets.** Il ne parle ni Docker, ni npm, ni Maven, ni APT. Il sert des fichiers en HTTP simple.
- **Pas de contrôle d'accès en lecture.** Tout ce qui est publié est lisible par quiconque atteint le serveur. Le registre doit donc rester sur un réseau privé, ou derrière un reverse proxy qui authentifie. Consultez [Sécurité](./operations/security.md).
- **Pas multi-nœud.** Un serveur possède un dossier de stockage. Consultez [Limites](./limitations.md).

> [!TIP]
> Le vocabulaire (produit, version, staging, latest) est nouveau pour vous ? Le [Glossaire](./glossary.md) définit chaque terme en une ligne.

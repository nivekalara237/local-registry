---
title: Démarrage rapide
description: Lancez un registre sur votre machine, publiez une première version et téléchargez-la, en cinq minutes environ.
---

Vous allez lancer un registre d’essai sur votre machine, publier une version et télécharger un fichier de cette version.

L’exemple utilise deux petits fichiers. Vous n’avez pas besoin de GoReleaser.

Pour publier sur un autre registre, la démarche est la même : seuls l'adresse et le token d'upload changent. Si vous n'exploitez pas ce registre vous-même, la personne ou l'équipe qui en est responsable vous les fournit.

## Avant de commencer

| Outil | Pourquoi |
| --- | --- |
| Go 1.27+ et un clone du dépôt | Construire le serveur (ou l'installer avec `curl -fsSL https://get.localregistry.dev | bash`, consultez [Installation](../operations/install.md)) |
| [`localrectl`](../reference/localrectl.md) (`curl -fsSL https://get.localregistry.dev/localrectl \| bash`) | Publier la version |
| curl | Lire et télécharger |

## 1. Lancer le serveur

Dans votre premier terminal, exécutez les commandes ci-dessous. Elles construisent le serveur, créent son dossier de stockage et le démarrent.

```sh
go build -o local-registry ./cmd
mkdir -p ~/registry-data

export LOCAL_REGISTRY_UPLOAD_TOKEN="$(openssl rand -hex 32)"
./local-registry serve --asset-path ~/registry-data
```

Le serveur écoute sur `http://localhost:8077`. Laissez-le tourner et ouvrez un second terminal pour la suite.

> [!NOTE]
> Le token est le seul secret. Les éditeurs (Upload, Publish, etc.) l'envoient, les lecteurs (téléchargement, API GET, etc.) n'en ont jamais besoin. Sans token, le serveur sert toujours les téléchargements mais refuse tout upload avec `403`.

## 2. Préparer une version

Dans le second terminal, préparez les fichiers à publier.

Les deux fichiers seront placés dans `out/`. Le fichier `registry.yaml`, créé à côté, décrit le produit.

```sh
mkdir -p out
echo "hello from v0.1.0" > out/hello.txt
tar czf out/hello_0.1.0.tar.gz -C out hello.txt

cat > registry.yaml <<'YAML'
apiVersion: local-registry/v1
displayName: Hello
description: Un premier produit, pour essayer Local Registry.
YAML
```

## 3. La publier

Dans le second terminal, remplacez le texte entre chevrons par le token utilisé au démarrage du serveur. Indiquez ensuite l’adresse du registre et lancez la publication.

```sh
export LOCAL_REGISTRY_UPLOAD_TOKEN="<le token de l'étape 1>"
export LOCAL_REGISTRY_URL=http://localhost:8077

localrectl publish hello --root out --version v0.1.0 --no-semver-standard \
  --product-file registry.yaml --latest
```

`localrectl` envoie les fichiers de `out/` et la fiche produit. Il demande ensuite au serveur de publier `v0.1.0`.

Dans cette commande, `--latest` désigne cette version comme version courante. L’option `--no-semver-standard` permet d’utiliser le préfixe `v`.

> [!TIP]
> Ajoutez `--dry-run` pour voir ce qui serait envoyé, sans rien envoyer et sans token.

La version publiée contient deux fichiers que vous n'avez pas envoyés : `checksums.txt` et `release.json`. Le serveur les a écrits. Consultez [Intégrité](../concepts/integrity.md) et [Le standard local-registry/v1](../concepts/standard-v1.md).

## 4. Lire et télécharger

Exécutez les trois commandes suivantes dans le second terminal. La première affiche les produits, la deuxième décrit la version courante et la troisième télécharge l’archive.

```sh
curl -s http://localhost:8077/products                    # tous les produits
curl -s http://localhost:8077/hello/releases/latest       # la dernière version, décrite
curl -fsSO http://localhost:8077/hello/artifacts/v0.1.0/files/hello_0.1.0.tar.gz
```

`/hello/releases/latest` renvoie le `release.json` de `v0.1.0` : ses fichiers, leur taille, leur sha256 et leur URL de téléchargement.

## Ce que vous venez de faire

Vous avez publié le produit `hello` et téléchargé son archive. Le serveur a aussi créé `checksums.txt` et `release.json` pour cette version.

## Pour aller plus loin

- Publier un vrai projet Go : [Première release GoReleaser](./first-release-goreleaser.md).
- Publier des fichiers qui ne sont pas des binaires : [Publier des fichiers sans GoReleaser](./first-release-files.md).
- Exploiter votre propre registre : [Installation](../operations/install.md) et [Sécurité](../operations/security.md).

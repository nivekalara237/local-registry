---
title: Dernière version
description: Comment une version d'un produit est désignée comme la dernière, pourquoi c'est explicite, et comment les clients la résolvent.
sidebar_label: Dernière version
---

Pour chaque produit, vous pouvez désigner une version comme version courante. Le registre l’appelle `latest`.

Quand un utilisateur demande `latest`, il reçoit la description de la version choisie. Cette page explique comment la choisir et comment la retrouver.

## Latest est une décision, pas un calcul

Le registre ne choisit pas automatiquement le numéro le plus élevé. Pour désigner une version comme courante au moment de publier, ajoutez `--latest` :

```sh
localrectl publish bridge --goreleaser-dir dist --product-file registry.yaml --latest
# ou, à la main : POST /bridge/artifacts/v1.4.2/publish?latest=true
```

C'est voulu. Le numéro le plus haut n'est pas toujours celui à déployer :

- une pré-version `v1.5.0-rc.1` ne doit pas partir en production par accident ;
- un correctif `v1.4.3` publié après `v1.5.0` ne doit pas prendre sa place ;
- vous pouvez vouloir publier une version, la tester, puis la promouvoir plus tard.

Publier sans `--latest` laisse la dernière version actuelle en place.

## Comment le serveur l'enregistre

Avec `latest=true`, juste après la publication, le serveur copie le `release.json` de la version dans le dossier du produit :

![Le release.json du produit est la marque : il désigne la dernière version](/img/how-the-server-records-it.svg)

Cette copie est la **marque**. La dernière version est la `version` qu'elle nomme, à condition que cette version soit publiée et ait son propre `release.json`. Sinon, le produit n'a pas de dernière version.

Le serveur copie aussi l'`artifacts.json` de la version à côté de la marque, pour les clients GoReleaser qui le lisent directement. Si la nouvelle dernière version n'a pas d'`artifacts.json`, l'ancienne copie est supprimée : les deux ne se contredisent jamais.

La marque est écrite dans un fichier temporaire puis renommée : les lecteurs voient l'ancienne latest ou la nouvelle, jamais un mélange.

## Comment les clients la résolvent

Ces routes acceptent `latest` à la place d'une version :

| Route | Renvoie |
| --- | --- |
| `GET /{product}/releases/latest` | Le `release.json` de la dernière version |
| `GET /{product}/index` | Le champ `latest` la nomme (`null` s'il n'y en a pas) |
| `GET /products` | La `latest` de chaque produit |
| `GET /{product}/artifacts` | L'`artifacts.json` de la dernière version, si elle en a un |
| `POST /releases/{product}/latest` | Les fichiers de la dernière version et leurs URLs |

> [!IMPORTANT]
> Pour télécharger un fichier, vous devez utiliser son numéro de version exact.

1. Demandez `/releases/latest` pour obtenir la description de la version courante.
2. Repérez dans cette description l’adresse du fichier voulu.
3. Téléchargez le fichier à cette adresse.

Une adresse contenant `/artifacts/latest/files/` répond `404`.

```sh
url=$(curl -fsS https://registry.corp.example/bridge/releases/latest |
  jq -r '.artifacts[] | select(.os == "linux" and .arch == "amd64") | .url')
curl -fsSLO "https://registry.corp.example$url"   # URL relative ; absolue si le serveur définit --public-url
```

Si le produit n'a pas de dernière version, ces routes répondent `404` (et l'index indique `"latest": null`).

## Changer latest après coup

Pour promouvoir une version publiée sans `--latest`, ou revenir à une version plus ancienne, copiez le `release.json` de cette version sur la marque. Il n'existe pas encore d'API pour cela. Consultez [Changer la dernière version](../guides/change-latest.md).

> [!NOTE]
> Les versions publiées avant l'existence de `release.json` ne peuvent pas être latest : elles n'ont rien à copier.

## Voir aussi

- [Produits et versions](./products-and-versions.md)
- [Consommer les versions](../guides/consume-releases.md)

---
title: API de téléchargement
description: Télécharger les fichiers d'une version publiée, ou tout fichier public par son chemin.
sidebar_label: Téléchargements
---

Pour télécharger un fichier d’une version, utilisez son adresse dans `release.json`. La première route ci-dessous permet aussi de construire cette adresse avec le produit, la version et le nom du fichier.

La seconde route permet de lire un fichier public à partir de son chemin, y compris dans l’ancienne organisation du stockage.

## Télécharger un fichier d'une version

`GET /{product}/artifacts/{version}/files/{name}`

Pour télécharger un fichier, remplacez `{product}`, `{version}` et `{name}` par le produit, le numéro de version et le nom du fichier.

Seules les versions publiées sont accessibles par cette route.

| Paramètre | Où | Description |
| --- | --- | --- |
| `product` | chemin | Nom du produit. |
| `version` | chemin | Version exacte. `latest` n'est **pas** accepté : résolvez-le d'abord avec [`GET /{product}/releases/latest`](./products.md). |
| `name` | chemin | Nom du fichier, encodé en pourcentage. |
| `Range` | en-tête, facultatif | Plage d'octets, pour reprendre un téléchargement. |
| `If-Modified-Since` | en-tête, facultatif | Téléchargement conditionnel. |

```sh
curl -fsSO https://registry.corp.example/bridge/artifacts/v1.4.2/files/bridge_1.4.2_linux_amd64.tar.gz
curl -fsS -C - -O https://registry.corp.example/bridge/artifacts/v1.4.2/files/bridge_1.4.2_windows_amd64.zip   # reprise
```

En-têtes de réponse :

| En-tête | Valeur |
| --- | --- |
| `Content-Type` | `application/octet-stream` |
| `Content-Disposition` | `attachment; filename=<name>` |
| `Content-Length`, `Last-Modified` | Taille et date de modification du fichier. |
| `Accept-Ranges` | `bytes` |

`Range` donne `206 Partial Content` ; `If-Modified-Since` donne `304 Not Modified` quand le fichier n'a pas changé.

**Les gros fichiers** peuvent se télécharger en plusieurs morceaux à la fois, ce qui est plus rapide, et reprendre après une coupure. `localrectl download` le fait de lui-même. Avec un autre outil, demandez un morceau avec `Range: bytes=0-67108863` : la réponse est `206` avec ce morceau seulement. Plusieurs morceaux peuvent être récupérés en même temps. Un morceau au-delà de la fin du fichier répond `416`. Vérifiez le fichier entier avec le sha256 de `release.json` une fois rassemblé.

| Statut | Cause (corps en texte brut) |
| --- | --- |
| `404` | Version non publiée, `version` vaut `latest`, nom invalide ou caché (`.x`), fichier absent, répertoire, ou lien symbolique qui sort du répertoire de la version. |

> [!TIP]
> Chaque fichier d'une version est listé avec son URL et son sha256 dans son `release.json` : lisez-le plutôt que de construire les URL à la main. Consultez [Consommer les versions](../../guides/consume-releases.md).

## Télécharger un fichier public par son chemin

`GET /assets/binary/{filePath}`

Télécharge un fichier public par son chemin relatif au `--asset-path` du serveur, encodé en **un seul** segment d'URL. `GET /assets/checksum/{filename}` est la même route sous un autre nom.

| Paramètre | Où | Description |
| --- | --- | --- |
| `filePath` | chemin | Chemin relatif au répertoire de données, `/` encodé en `%2F`. |

```sh
curl -fsS -OJ "https://registry.corp.example/assets/binary/bin.local%2Fassets%2Fbinaries%2Fbridge%2Fv1.4.2%2Fbridge_1.4.2_checksums.txt"
```

Encodez le chemin avec la fonction d'échappement de chemin de votre langage : `encodeURIComponent` en JavaScript, `url.PathEscape` en Go, `urllib.parse.quote(p, safe="")` en Python.

| Servi | Non servi (`404`, texte brut) |
| --- | --- |
| `bin.local/assets/…` (versions publiées) | le staging : `bin.local/.uploads/…`, `bin.local/.uploads-tmp/…` |
| `assets/…` (arborescence historique) | tout autre chemin sous le répertoire de données, comme `bin.local/audit.log` |
| | tout chemin dont un segment commence par `.` |
| | un lien symbolique qui sort du répertoire de données (vérifié à l'ouverture du fichier) |
| | un répertoire |
| | un chemin doublement encodé ou non normalisé (`a%2F%2Fb`) |

Les en-têtes de réponse sont les mêmes que ci-dessus, `Range` compris.

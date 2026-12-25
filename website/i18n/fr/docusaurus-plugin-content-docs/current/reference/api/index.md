---
title: API HTTP
description: Conventions communes à toutes les routes de l'API HTTP de Local Registry, et liste de toutes les routes.
sidebar_label: Vue d'ensemble
---

L’API HTTP permet de consulter les versions publiées et d’en publier de nouvelles.

Le tableau ci-dessous indique ce que renvoie chaque route. Les liens ouvrent les pages qui détaillent leurs paramètres et leurs réponses.

## URL de base

Par défaut, le serveur écoute sur `http://localhost:8077` (`--address`, `--port`), ou en `https://` quand TLS est activé. Derrière un reverse proxy, renseignez `--public-url` (par exemple `https://registry.corp.example`) : les URL de téléchargement que le serveur écrit (`release.json`, `artifacts.json` réécrit, réponses de `POST /releases`) deviennent alors des URL absolues sous cette adresse. Sans cette option, ce sont des chemins relatifs comme `/bridge/artifacts/v1.4.2/files/bridge_1.4.2_linux_amd64.tar.gz`.

## Routes

| Méthode | Route | Auth | Renvoie | Page |
| --- | --- | --- | --- | --- |
| `GET` | `/products` | — | Tous les produits, avec leur dernière version | [Produits](./products.md) |
| `GET` | `/products/search` | — | Les produits qui répondent à des critères, une page à la fois | [Produits](./products.md) |
| `GET` | `/{product}/index` | — | `index.json` : la fiche du produit et ses versions | [Produits](./products.md) |
| `GET` | `/{product}/releases/{version}` | — | `release.json` d'une version (`latest` accepté) | [Produits](./products.md) |
| `GET` | `/{product}/artifacts` | — | `artifacts.json` de la dernière version | [Artifacts](./artifacts.md) |
| `GET` | `/{product}/artifacts/{version}` | — | `artifacts.json` d'une version | [Artifacts](./artifacts.md) |
| `GET` | `/artifacts/metadatas/{product}` | — | `metadata.json` d'une version (par défaut : la dernière) | [Artifacts](./artifacts.md) |
| `GET` | `/artifacts/all` | — | Fichiers bruts du catalogue, pour chaque répertoire | [Artifacts](./artifacts.md) |
| `GET` | `/healthz`, `/livez` | — | Sonde de vivacité | [Artifacts](./artifacts.md) |
| `GET` | `/whoami` | toujours | L'appelant authentifié | [Qui suis-je](#qui-suis-je) |
| `POST`, `DELETE` | `/auth/session` | connexion | Connexion et déconnexion par cookie (`auth.session.enable`) | [Session de connexion](#session-de-connexion) |
| `GET` | `/{product}/artifacts/{version}/files/{name}` | — | Un fichier d'une version publiée | [Téléchargements](./downloads.md) |
| `GET` | `/assets/binary/{filePath}` | — | Un fichier public, par son chemin | [Téléchargements](./downloads.md) |
| `GET` | `/assets/checksum/{filename}` | — | Identique à `/assets/binary` | [Téléchargements](./downloads.md) |
| `PUT` | `/{product}/artifacts/{version}/files/{name}` | jeton | Déposer un fichier en staging | [Dépôt](./upload.md) |
| `POST` | `/{product}/artifacts/{version}/publish` | jeton | Vérifier et publier une version | [Dépôt](./upload.md) |
| `GET` | `/capabilities` | — | Ce que le serveur sait faire pour les gros fichiers | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `POST` | `/{product}/artifacts/{version}/uploads` | jeton | Annoncer un gros fichier | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `PUT` | `/{product}/artifacts/{version}/uploads/{id}/parts/{n}` | jeton | En envoyer un morceau | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `GET` | `/{product}/artifacts/{version}/uploads/{id}` | jeton | Les morceaux reçus | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `POST` | `/{product}/artifacts/{version}/uploads/{id}/complete` | jeton | Vérifier le fichier et le mettre en staging | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `DELETE` | `/{product}/artifacts/{version}/uploads/{id}` | jeton | Annuler | [Dépôt](./upload.md#envoi-de-gros-fichiers) |
| `POST` | `/releases/{product}/{version}` | — | Fichiers d'une version avec leur URL de téléchargement | [Historique](./legacy.md) |
| `POST` | `/releases/{version}` | — | Dépréciée : `/releases/gitlab/{version}` | [Historique](./legacy.md) |

Par défaut, les routes de lecture ne demandent aucune authentification. Les routes de dépôt et `/whoami` exigent des identifiants : le jeton de dépôt (`Authorization: Bearer`), avec `auth.type: basic` un utilisateur (`Authorization: Basic`), ou avec `auth.type: oauth2` un token d'un émetteur de confiance (`Authorization: Bearer`). Les routes de dépôt exigent aussi la permission `publish`. Avec `--anonymous-read=false`, les routes de lecture exigent aussi des identifiants qui portent la permission `read` ; `/healthz`, `/livez`, `/capabilities` et `/registry/json-schema` restent publiques. Consultez [Authentification](../../operations/authentication.md).

## Noms

`{product}`, `{version}` et `{name}` doivent respecter `[A-Za-z0-9._-]+` et n'être ni `.` ni `..`.

- Un nom refusé donne `404` sur les routes de lecture et `400` sur les routes de dépôt.
- `latest` est une version valide **en lecture** : la dernière version du produit (voir [Dernière version](../../concepts/latest.md)). Ce n'est pas une version de dépôt.
- Les noms de produit `products`, `capabilities` et `whoami` sont réservés.
- Les noms de version `artifacts.json`, `artifacts.goreleaser.json`, `release.json` et `index.json` sont réservés : leur répertoire prendrait la place d'un fichier du produit.

Chaque variable de chemin est **un seul segment**. Dans `/assets/binary/{filePath}`, encodez `/` en `%2F`. Les noms sont décodés une seule fois : `%252F` reste `%2F`. Un `..` ou un `//` littéral dans l'URL reçoit une redirection `301` vers le chemin nettoyé.

## Qui suis-je

`GET /whoami` renvoie l'appelant que le serveur a authentifié. La route exige toujours des identifiants, quel que soit `--anonymous-read`, et ne modifie rien : un client vérifie ses identifiants avec elle avant de les garder.

```sh
curl -u alice:le-mot-de-passe https://registry.corp.example/whoami
```

```json
{
  "method": "basic",
  "name": "alice",
  "subject": "basic:alice",
  "scopes": ["read", "publish"]
}
```

Avec le jeton de dépôt :

```json
{
  "method": "token",
  "name": "upload-token",
  "subject": "token:4ae3c36ce073",
  "scopes": ["read", "publish", "delete", "update-product"],
  "tokenId": "4ae3c36ce073"
}
```

Avec un token OAuth2 :

```json
{
  "method": "oauth2",
  "name": "alice",
  "email": "alice@corp.example",
  "subject": "oauth2:keycloak:8f3c…",
  "scopes": ["read", "publish"],
  "roles": ["lr-publishers"]
}
```

| Champ | Contenu |
| --- | --- |
| `method` | `token`, `basic` ou `oauth2`. |
| `name` | Le nom d'utilisateur, `upload-token`, ou le nom lu dans un token OAuth2 (`claims.name`). |
| `email` | L'email lu dans un token OAuth2, quand `claims.email` est défini. |
| `subject` | Le nom de l'appelant dans le journal d'audit et `publishedBy` : `basic:<utilisateur>`, `oauth2:<émetteur>:<sub>`, ou `token:<token_id>` (`publishedBy` ne contient que le `token_id`). |
| `scopes` | Les [permissions](../../operations/authentication.md#permissions) accordées à l'appelant : `read`, `publish`, `delete`, `update-product`. Toutes pour le jeton de dépôt. |
| `roles`, `tokenPermissions` | Ce que le serveur a lu dans un token OAuth2 (`claims.roles`, `claims.permissions`), avant d'en tirer les permissions. Pratique pour vérifier un chemin de claim. |
| `tokenId` | Le `token_id` du jeton de dépôt (méthode `token` seulement). |

Aucun secret n'est jamais renvoyé. La réponse porte `Cache-Control: no-store`. `401` si les identifiants sont absents ou faux, `403` si le serveur n'a aucune authentification. Un serveur antérieur à cette route répond `404`.

Avec les [sessions de connexion](../../operations/security.md#sessions-de-connexion), `/whoami` accepte aussi le cookie de session.

## Session de connexion

Seulement avec `auth.session.enable: true` ; sinon ces routes répondent `404`. Pour les navigateurs : les autres clients envoient `Authorization` à chaque requête.

`POST /auth/session` connecte avec les identifiants de l'en-tête `Authorization` (Basic, le jeton de dépôt ou un token OAuth2), avec un corps vide. Une session ouverte avec un token OAuth2 s'arrête à l'expiration du token, si elle arrive avant : `Max-Age` l'indique. Il répond `200`, le même JSON que `/whoami`, et le cookie :

```
Set-Cookie: __Host-lr_session=<id>; Path=/; Max-Age=86400; HttpOnly; Secure; SameSite=Strict
```

| Statut | Quand |
| --- | --- |
| `400 sessions need https` | http simple vers un autre hôte que `localhost` ou une adresse de loopback. |
| `401` | Identifiants absents ou faux, avec les challenges `WWW-Authenticate` habituels. |
| `403` | L'`Origin` de la page n'est ni dans `cors.allowed-origins`, ni celle du serveur. |
| `429` | 5 connexions échouées en une minute depuis cette adresse pour cet utilisateur ; `Retry-After` donne l'attente en secondes. |

Un cookie envoyé avec la connexion n'est jamais réutilisé : sa session se termine et un nouvel identifiant est émis.

`DELETE /auth/session` termine la session du cookie et l'efface (`Max-Age=0`). Il répond toujours `204`, même sans session.

Avec le cookie, chaque `GET` et `HEAD` est authentifié. Un cookie inconnu ou expiré répond `401` et efface le cookie. Les écritures ignorent le cookie : elles exigent `Authorization`.

Quand une requête porte `X-Requested-With: localreui`, un `401` annonce seulement `WWW-Authenticate: Session`, pour que le navigateur n'affiche pas sa propre fenêtre de connexion. `GET /capabilities` indique à un client si les sessions sont actives :

```json
"auth": {
  "schemes": ["basic", "bearer"],
  "session": true
}
```

## Méthodes

Toute route `GET` répond aussi à `HEAD`. Une mauvaise méthode répond `405` avec un en-tête `Allow`. Un chemin inconnu répond `404 page not found` en texte brut.

## Réponses et erreurs

Les routes JSON répondent `Content-Type: application/json`. En cas d'erreur, le corps est :

```json
{
  "error": "version bridge/v1.4.2 is already published and cannot be changed"
}
```

Les routes de fichiers (téléchargements) et les erreurs de routage répondent en texte brut.

Le message `error` est destiné aux humains et aux scripts. Pour un `500`, il vaut toujours `internal error` : la vraie cause n'est écrite que dans le journal du serveur (et dans le journal d'audit pour les routes de dépôt). Tous les messages sont listés dans [Erreurs](../errors.md).

| Statut | Signification |
| --- | --- |
| `200` | OK |
| `201` | Fichier déposé en staging |
| `301` | Chemin nettoyé (`..`, `//`) |
| `400` | Nom ou paramètre invalide, nom réservé |
| `401` | Jeton absent ou faux, avec `WWW-Authenticate: Bearer` |
| `403` | Dépôt désactivé : aucun jeton configuré sur le serveur |
| `404` | Introuvable, ou nom refusé sur une route de lecture |
| `405` | Mauvaise méthode |
| `409` | Version déjà publiée |
| `413` | Fichier ou version trop volumineux |
| `422` | Contenu refusé : `registry.yaml`, `CHANGELOG.md`, checksums, `artifacts.json`, `metadata.json`, ou quota de fichiers |
| `500` | Erreur interne ; la cause n'est que dans le journal du serveur |
| `507` | Zone de staging pleine, ou disque presque plein |

## Authentification

Les routes de dépôt exigent `Authorization: Bearer <token>` (le jeton de dépôt ou un token OAuth2), ou `Authorization: Basic …` pour un utilisateur de `auth.type: basic`, vérifiés avant toute autre chose, puis la permission `publish`. Un `401` porte un en-tête `WWW-Authenticate` par schéma accepté ; un `403 permission publish required` signifie des identifiants valides sans cette permission. Consultez [Dépôt](./upload.md) et [Authentification](../../operations/authentication.md).

Passez l'en-tête à curl sur son entrée standard, pour que le jeton n'apparaisse jamais dans la liste des processus :

```sh
printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" |
  curl -fsS -H @- -X POST https://registry.corp.example/bridge/artifacts/v1.4.2/publish
```

## Fraîcheur

Le serveur lit le disque à chaque requête et ne garde aucun cache : un fichier copié à la main sous le répertoire de données est visible immédiatement.

## Délais

| Délai | Valeur | Portée |
| --- | --- | --- |
| Lecture des en-têtes de la requête | 5 s | toutes les requêtes |
| Écriture de la réponse | **20 s** | toutes les routes sauf le dépôt, la publication et les téléchargements de fichiers |
| Inactivité d'un téléchargement | 20 s | téléchargements de fichiers : entre deux blocs envoyés |
| Lecture et écriture | 30 min | `PUT …/files/{name}`, `POST …/publish`, `PUT …/parts/{n}`, `POST …/complete` |
| Connexion keep-alive inactive | 60 s | toutes les connexions |

Un téléchargement n'a pas de durée maximale. Il n'est coupé que s'il reste bloqué 20 s : reprenez-le avec `Range` (`curl -C -`).

Avec `storage-downloads: redirect` (bucket uniquement), les routes de fichiers répondent à `GET` par `302` vers une URL signée du bucket : suivez-la (`curl -L`). `HEAD`, `304` et `404` sont traités par le serveur. Consultez [Téléchargements signés](../cli.md#téléchargements-signés).

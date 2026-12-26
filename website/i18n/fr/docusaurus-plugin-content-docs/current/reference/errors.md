---
title: Erreurs
description: Tous les messages d'erreur du serveur, groupés par phase, avec leur cause et leur correction.
sidebar_label: Erreurs
---

Toute erreur d'une route JSON est un code de statut et un corps `{"error": "<message>"}`. Les messages ci-dessous sont les chaînes exactes du serveur, en anglais ; `<…>` marque une valeur remplie. Un `500` dit toujours `internal error` : la vraie cause est dans le journal du serveur, et dans le journal d'audit pour les routes de dépôt. Pour partir des symptômes plutôt que des messages, voir [Dépannage](../troubleshooting.md).

## Authentification

Routes de dépôt uniquement (`PUT …/files/{name}`, `POST …/publish`, et les routes d'un envoi de gros fichier).

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `403` | `upload is disabled: no token configured` | Le serveur tourne sans jeton (`LOCAL_REGISTRY_UPLOAD_TOKEN`, `auth.token.value`, `upload-token`), ni utilisateurs Basic, ni émetteurs OAuth2. | Configurez un jeton sur le serveur et redémarrez-le. Consultez [Authentification](../operations/authentication.md#token). |
| `401` | `invalid or missing bearer token` | `auth.type: token` ou `oauth2` : pas d'en-tête `Authorization`, autre schéma que `Bearer`, mauvais jeton, ou token OAuth2 refusé (expiré, mauvaise audience…). | Envoyez `Authorization: Bearer <token>`. Pour le jeton d'upload, comparez les `token_id` avec `local-registry config` ; pour un token OAuth2, lisez le `reason` de l'événement `auth_failed` du [journal d'audit](../operations/audit-log.md). Consultez [Quand un token est refusé](../operations/authentication.md#quand-un-token-est-refusé). |
| `401` | `invalid or missing credentials: send Basic or Bearer` | `auth.type: basic` : pas d'en-tête `Authorization`, mauvais nom d'utilisateur ou mot de passe, ou mauvais jeton. Les en-têtes `WWW-Authenticate` listent les schémas acceptés. | Envoyez `curl -u <utilisateur>:<mot-de-passe>`, ou le jeton. Consultez [Authentification Basic](../operations/authentication.md#authentification-basic). |
| `403` | `permission <nom> required` | Des identifiants valides sans la permission que demande la route : `publish` pour envoyer ou publier, `read` pour lire avec `--anonymous-read=false`. | Accordez-la : `scopes` de l'utilisateur Basic, ou bloc `permissions` de l'émetteur OAuth2. Consultez [Permissions](../operations/authentication.md#permissions). |
| `401` | `session expired or unknown: log in again` | Une lecture est arrivée avec un cookie de session expiré, déconnecté, ou perdu au redémarrage. Le cookie est effacé. | Reconnectez-vous. Consultez [Sessions de connexion](../operations/security.md#sessions-de-connexion). |
| `400` | `sessions need https` | Une connexion (`POST /auth/session`, `/auth/oidc/<name>/login`) en http simple vers un autre hôte que `localhost`. | Servez en https, ou envoyez `X-Forwarded-Proto: https` depuis le reverse proxy TLS. |
| `403` | `origin <origin> may not log in: add it to cors.allowed-origins` | Une connexion ou déconnexion depuis une page d'une autre origine. | Ajoutez l'origine de l'interface web à `cors.allowed-origins`. |
| `429` | `too many failed logins: retry later` | 5 connexions échouées en une minute depuis cette adresse pour cet utilisateur. | Attendez les secondes de `Retry-After`, et vérifiez le mot de passe. |
| `403` | `X-CSRF-Token required: a write with the session cookie must send the csrfToken of the login or of /whoami` | Une écriture est arrivée avec le cookie de session, sans son jeton anti-CSRF ou avec un autre. | Envoyez le `csrfToken` de la connexion ou de `GET /whoami` dans `X-CSRF-Token`. Consultez [Écritures avec le cookie](../operations/security.md#écritures-avec-le-cookie). |
| `403` | `origin <origin> may not write with the session cookie: add it to cors.allowed-origins` | Une écriture avec le cookie de session depuis une page d'une autre origine. | Ajoutez l'origine de l'interface web à `cors.allowed-origins`. |
| `401` | `invalid user name or password` | Un self-login OIDC refusé : mauvais mot de passe, ou ID token refusé. | Vérifiez le mot de passe ; la `reason` de l'événement `session_login_failed` dit pourquoi. Consultez [Quand une connexion est refusée](../operations/authentication.md#quand-une-connexion-est-refusée). |
| `404` | `no redirect login for issuer "<name>"`, `no self-login for issuer "<name>"` | Aucun émetteur de ce nom n'a de bloc `login`, ou cette façon de se connecter est désactivée. | Vérifiez `login.redirect` et `login.self-login`, et les noms dans `GET /capabilities`. |
| `400` | `invalid return_to` | Le `return_to` d'une connexion par redirection n'est pas un chemin de l'interface web. | Envoyez un chemin qui commence par un seul `/`. |
| `415` | `send the user name and the password as JSON (Content-Type: application/json)` | Un self-login OIDC sans corps JSON. | Envoyez `{"username": …, "password": …}` avec `Content-Type: application/json`. |
| `404` | `no logout at issuer "<name>"` | Une déconnexion chez le fournisseur pour un émetteur sans bloc `login`, dont le fournisseur n'a pas d'`end_session_endpoint` (Dex), ou sans `public-url` ni `logout-redirect-url`. | Ne proposez la déconnexion que si `GET /capabilities` affiche `logout`. Consultez [Se déconnecter chez le fournisseur](../operations/authentication.md#se-déconnecter-chez-le-fournisseur). |
| `415` | `submit the logout as a form (Content-Type: application/x-www-form-urlencoded)` | Une déconnexion chez le fournisseur envoyée en JSON, ou par `fetch`. | Envoyez un formulaire avec `csrf_token` et `return_to`. |
| `502` | `identity provider unavailable: retry later` | Le registry ne joint pas le fournisseur d'une connexion OIDC. | Vérifiez le réseau entre le registry et le fournisseur ; le log du serveur donne la cause. |
| `503` | `too many logins in progress: retry later` | 1000 connexions par redirection commencées dans les 5 dernières minutes ne sont pas terminées. | Attendez `Retry-After`. Autant de connexions à la fois peuvent être une attaque. |
| `401` | l'un des messages ci-dessus, sur une lecture | Le serveur tourne avec `--anonymous-read=false` : les lectures exigent aussi des identifiants, qui portent la permission `read`. | Envoyez des identifiants. Consultez [Protéger les lectures](../operations/security.md#protéger-les-lectures). |

## Noms

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `400` | `invalid product or version name` | Un nom hors de `[A-Za-z0-9._-]`, `.`, `..`, ou la version `latest` sur une route de dépôt. | Utilisez un nom valide : un tag git comme `v1.4.2` l'est. |
| `400` | `product name products is reserved` | `products` entrerait en conflit avec `GET /products`. | Choisissez un autre nom de produit. |
| `400` | `version name <version> is reserved` | `artifacts.json`, `artifacts.goreleaser.json`, `release.json` ou `index.json` comme version. | Choisissez un autre nom de version. |
| `400` | `invalid file name: use [A-Za-z0-9._-] only` | Un nom de fichier avec des espaces, des `/` ou d'autres caractères. | Renommez le fichier. |
| `400` | `<name> is reserved: publishing writes it` | Dépôt de `artifacts.goreleaser.json`, `release.json` ou `index.json`. | Ne l'envoyez pas : le serveur l'écrit. |
| `400` | `latest must be true or false` | `publish?latest=` avec une autre valeur. | Utilisez `true` ou `false`. |
| `404` | `not found` | Sur les routes de lecture, un nom invalide donne `404`. | Vérifiez le nom. |

## État de la version

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `409` | `version <product>/<version> is already published and cannot be changed` | Une version publiée est immuable. | Publiez une nouvelle version. |
| `404` | `nothing uploaded for <product>/<version>` | Publication appelée avant tout dépôt, ou après la purge du staging. | Déposez les fichiers, puis publiez. |

## Quotas et disque

Levées pendant le dépôt. Consultez [Quotas et staging](../operations/quotas-and-staging.md).

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `413` | `file exceeds <bytes> bytes` | Un fichier au-delà de `--max-upload-mb`. | Relevez la limite, ou découpez le fichier. |
| `413` | `version <product>/<version> would exceed its staging quota of <bytes> bytes` | Les fichiers en staging de la version dépasseraient `--max-version-mb`. | Relevez la limite, ou publiez moins de fichiers. |
| `422` | `version <product>/<version> already has <n> staged files (limit <n>)` | Plus de fichiers que `--max-version-files`. Remplacer un fichier en staging reste permis. | Relevez la limite, ou regroupez des fichiers dans une archive. |
| `507` | `upload staging area is full (limit <bytes> bytes): publish or abandon pending versions` | L'ensemble des versions en staging dépasse `--max-staging-mb`. | Publiez les versions en attente, supprimez les versions abandonnées, ou relevez la limite. |
| `507` | `not enough free disk space on the registry` | Le dépôt laisserait moins que `--min-free-mb` de libre. | Libérez de l'espace ou agrandissez le volume. |

## Contenu des fichiers

Levées au dépôt du fichier.

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `422` | `sha256 mismatch: got <actual>, X-Checksum-Sha256 says <expected>` | Les octets reçus ne sont pas ceux annoncés : transfert corrompu, ou mauvais fichier. | Renvoyez le fichier ; vérifiez le fichier local. |
| `422` | `registry.yaml: <reason>`, `registry.yaml is larger than 64 KiB` | Fiche produit invalide. | Corrigez le fichier : chaque raison est listée dans [registry.yaml](./registry-yaml.md). |
| `422` | `CHANGELOG.md is larger than 1 MiB` | Notes de version trop volumineuses. | Ne gardez que les versions récentes, ou la section de cette version. |
| `422` | `CHANGELOG.md is not UTF-8 text` | Un fichier binaire, ou un autre encodage. | Enregistrez-le en UTF-8. |

### artifacts.json

Levées au dépôt d'`artifacts.json`, puis de nouveau à la publication. Consultez [Règles de dépôt](./upload-rules.md).

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `422` | `artifacts.json is larger than 32 MiB` | Trop volumineux. | — |
| `422` | `artifacts.json is not a JSON array of objects` | Ce n'est pas le format de goreleaser. | Envoyez `dist/artifacts.json` tel que GoReleaser l'a écrit. |
| `422` | `artifacts.json: entry <i> is null` | Un `null` dans le tableau. | Retirez-le. |
| `422` | `artifacts.json: name, path and type must be strings: <reason>` | Un champ du mauvais type. | Corrigez l'entrée. |
| `422` | `artifacts.json: a <type> entry has no name` | Une entrée publiée sans `name`. | Corrigez l'entrée. |
| `422` | `artifacts.json lists <name> twice` | Deux fichiers publiés de même nom. | Renommez-les dans `.goreleaser.yaml`. |
| `422` | `artifacts.json lists "<name>", a name that cannot be uploaded` | Un nom invalide ou réservé. | Renommez le fichier. |
| `422` | `artifacts.json references <name>, which is not uploaded: upload every file first, artifacts.json last` | `artifacts.json` envoyé avant un fichier qu'il liste, ou ce fichier manque. | Déposez le fichier, puis `artifacts.json` à nouveau. |
| `422` | `<name>: sha256 is <actual> but artifacts.json says <expected>` | Le fichier en staging n'est pas celui que GoReleaser a construit. | Déposez le bon fichier. |

## Publication

Levées par `POST …/publish`, dans cet ordre. Rien n'est publié ; le staging est conservé.

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `422` | `several checksums files: <a> and <b>` | Deux fichiers finissant par `checksums.txt`. | N'en gardez qu'un. |
| `422` | `registry.yaml not uploaded: every version needs its product card` | Pas de fiche produit. | Déposez `registry.yaml`, puis publiez à nouveau. |
| `422` | `<checksums>: line <n> is not "<sha256>  <name>"` | Une ligne mal formée dans le fichier de checksums. | Envoyez le fichier écrit par GoReleaser ou `sha256sum`. |
| `422` | `<name> is not listed in <checksums>` | Un fichier en staging que le fichier de checksums ne couvre pas. | Ajoutez-le aux checksums, ou ne le déposez pas ; ou n'envoyez aucun fichier de checksums et laissez la publication en écrire un. |
| `422` | `<name>: sha256 is <actual> but <checksums> says <expected>` | Le fichier en staging diffère des checksums. | Déposez le bon fichier. |
| `422` | `metadata.json is not valid JSON` | `metadata.json` corrompu. | Envoyez celui de GoReleaser, ou aucun. |
| `422` | `metadata.json has neither tag nor version` | Ce n'est pas le `metadata.json` de goreleaser. | Envoyez celui de GoReleaser, ou aucun. |
| `422` | `metadata.json describes <tag> (version <v>), not <version>` | `metadata.json` d'un autre build. | Publiez sous la version que GoReleaser a construite, ou envoyez le bon fichier. |
| `422` | `<name> is uploaded but artifacts.json does not list it` | Avec `artifacts.json`, un fichier en staging qu'il ne publie pas. | Listez le fichier (`release.extra_files`) ou ne le déposez pas. |
| `422` | `no artifact to publish: upload at least one file besides registry.yaml` | Seuls la fiche, les notes, les métadonnées, les checksums ou des pièces jointes sont en staging. | Déposez les fichiers de la version. |
| `500` | `internal error` | Erreur de disque ou de droits. Quand le journal du serveur indique `version published but latest not updated` ou `version published but index.json not updated`, la version **est** publiée. | Lisez le journal du serveur ; voir [Règles de dépôt](./upload-rules.md). |

## Envoi de gros fichiers

Levées par les routes d'un [envoi de gros fichier](../guides/publish-large-files.md) (`…/uploads`). Les contrôles des noms, de la version publiée et des quotas ci-dessus s'appliquent aussi. Quand la fin de l'envoi échoue, rien n'est perdu : les morceaux reçus sont gardés.

| Statut | Message | Cause | Correction |
| --- | --- | --- | --- |
| `400` | `invalid JSON body: …` | Le corps de l'annonce ou de la fin n'est pas du JSON valide. | Envoyez `{"name": …, "size": …}` ou `{"sha256": …}`. |
| `400` | `size must be positive` | La taille annoncée manque ou vaut zéro. | Envoyez la taille du fichier, en octets. |
| `413` | `file exceeds <bytes> bytes` | Le fichier dépasse `max-chunked-upload-mb`. | Relevez `max-chunked-upload-mb`. |
| `422` | `<name> is sent with PUT …/files/<name>` | `registry.yaml`, `CHANGELOG.md`, `artifacts.json` et `metadata.json` ne s'envoient pas en morceaux. | Envoyez-les par `PUT …/files/{name}`. |
| `429` | `too many upload sessions in progress` | `max-upload-sessions` gros envois sont en cours. | Terminez-en ou annulez-en, ou relevez `max-upload-sessions`. |
| `404` | `upload session not found` | L'envoi a expiré (`upload-session-ttl`), a été terminé ou annulé, ou appartient à une autre version. | Recommencez l'envoi. |
| `400` | `part number must be between 1 and <n>` | Ce morceau n'existe pas. | Envoyez les morceaux 1 à `parts_count`. |
| `411` | `Content-Length is required: part <n> is <bytes> bytes` | Le morceau est parti sans sa taille. | Envoyez un `Content-Length` (curl `-T` le fait). |
| `400` | `part <n> must be <bytes> bytes, not <bytes>` | Le morceau n'a pas la bonne taille. | Découpez le fichier en morceaux de `part_size` octets. |
| `400` | `X-Checksum-Sha256 is required: the hex sha256 of the part` | Le sha256 du morceau manque. | Envoyez-le dans `X-Checksum-Sha256`. |
| `422` | `sha256 mismatch for part <n>: got <actual>, X-Checksum-Sha256 says <expected>` | Le morceau a été abîmé en route. | Renvoyez-le. |
| `409` | `part <n> is being uploaded` | Ce morceau est déjà en train d'arriver, ou la fin a été demandée pendant qu'un morceau arrive. | Attendez, puis réessayez. |
| `409` | `the upload session is being completed` | L'envoi est en train de se terminer. | Attendez la réponse de la fin. |
| `400` | `sha256 is required: the hex sha256 of the whole file` | Le sha256 du fichier manque. | Envoyez `{"sha256": …}`. |
| `422` | `missing parts: <numbers>` | Des morceaux ne sont pas arrivés (les 50 premiers, puis `and <n> more`). | Envoyez-les, puis terminez à nouveau. |
| `422` | `sha256 mismatch: got <actual>, the client says <expected>` | Le fichier rassemblé n'est pas l'original : un morceau vient d'un autre fichier. | Renvoyez les mauvais morceaux, ou annulez et recommencez. |

## Routes de lecture

| Statut | Message | Cause |
| --- | --- | --- |
| `404` | `not found` | Produit ou version inconnus, pas de dernière version, version sans le fichier demandé (`artifacts.json`, `metadata.json`, `release.json`), ou nom invalide. |
| `404` | `404 page not found` (texte brut) | Chemin inconnu. |
| `404` | `404 page not found` (texte brut) | Sur les routes de téléchargement : fichier absent, en staging, caché, hors des arborescences publiques, ou `latest` utilisé comme version. |
| `405` | `Method Not Allowed` (texte brut) | Mauvaise méthode, comme `GET /releases/…`. L'en-tête `Allow` donne la bonne. |
| `400` | `unknown parameter "<name>": use q, keyword, …` | `GET /products/search` avec un paramètre qu'il ne connaît pas, souvent une faute de frappe. | Utilisez les paramètres de [Rechercher des produits](./api/products.md#rechercher-des-produits). |
| `400` | `limit must be between 1 and 100`, `sort must be one of …`, `… must be true or false`, `label "<label>" must be key=value, …`, `updatedSince must be a date: YYYY-MM-DD` | `GET /products/search` avec des valeurs invalides ; un seul message les liste toutes, séparées par `;`. | Corrigez chaque valeur. |
| `400` | `invalid cursor` | Un `cursor` que le serveur n'a pas écrit, ou tronqué. | Renvoyez la valeur `next` telle quelle, encodée pour l'URL. |
| `400` | `cursor does not match the query: keep the same filters and sort` | Un curseur envoyé avec d'autres critères ou un autre `sort` que la page dont il vient. | Gardez les critères et le `sort` de la première page ; seul `limit` peut changer. |
| `500` | `<product>/<version>/release.json is not valid JSON` | Un `release.json` endommagé sur le disque. |
| `500` | `internal error` | Disque illisible, ou `artifacts.json` ou `metadata.json` stocké qui n'est pas du JSON valide. |

## Démarrage du serveur

Les erreurs de démarrage sont écrites sur stderr sous la forme `Error: <message>`, et le processus sort avec le code `2` (configuration) ou `1` (exécution). Elles sont listées dans [Ligne de commande](./cli.md).

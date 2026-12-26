---
title: Journal des modifications
sidebar_label: Changelog
description: Les changements de local-registry qui concernent les exploitants, les publieurs et les clients.
---

Cette page liste les changements de local-registry qui comptent pour ceux qui l'exploitent, y publient ou y lisent. Les versions suivent le [versionnage sémantique](https://semver.org). Avant `1.0.0`, les pré-releases peuvent encore changer de comportement.

## Non publié

### Ajouté

- **Authentification Basic** : `auth.type: basic` permet à des utilisateurs avec mot de passe de publier, à côté du token d'upload. Les mots de passe sont stockés encodés en base64 (pas hashés), dans le fichier de configuration ou dans un fichier d'utilisateurs CSV, JSON ou YAML, avec `${VAR}` développé. Consultez [Authentification Basic](operations/authentication.md#authentification-basic).
- **La section `auth`** du fichier de configuration : `auth.type`, `auth.token.value`, `auth.basic.*`, `auth.oauth2.*`. Les sections `oidc` et `ldap` sont acceptées mais pas lues. Consultez [Authentification](reference/cli.md#authentification).
- **`--anonymous-read=false`** : toute lecture exige des identifiants, sauf `/healthz`, `/livez`, `/capabilities` et `/registry/json-schema`. Les lectures restent publiques par défaut. Consultez [Protéger les lectures](operations/security.md#protéger-les-lectures).
- **`GET /livez`** : la sonde de vie sous son nom Kubernetes, même réponse que `/healthz`.
- **CORS** : une page d'une origine autorisée peut envoyer `Authorization` sur les lectures, et lire `WWW-Authenticate`. Elle ne peut toujours pas envoyer de fichiers.
- **Sessions de connexion** (`auth.session.enable`, désactivées par défaut) : l'interface web se connecte une fois sur `POST /auth/session` et lit avec un cookie `HttpOnly` ; `DELETE /auth/session` déconnecte. Les sessions sont gardées en mémoire. `GET /capabilities` gagne `auth.schemes` et `auth.session`. Consultez [Sessions de connexion](operations/security.md#sessions-de-connexion).
- **La connexion OIDC** (`auth.type: oidc`) : les personnes se connectent à l'interface web auprès de leur fournisseur d'identité, par redirection vers sa page de connexion (authorization code avec PKCE), ou avec le formulaire de l'interface (`login.self-login`, désactivé par défaut). Se configure avec un bloc `login` sur un émetteur de `auth.oauth2.issuers` ; les tokens des émetteurs et le token d'upload continuent de fonctionner. Nouvelles routes `/auth/oidc/{name}/login` et `/auth/oidc/{name}/callback` ; `GET /capabilities` gagne `auth.oidc`. Consultez [OIDC](operations/authentication.md#oidc).
- **Déconnexion chez le fournisseur OIDC** (OpenID Connect RP-Initiated Logout) : `POST /auth/oidc/{name}/logout` termine la session du registry et celle du fournisseur, quand le fournisseur a un `end_session_endpoint` (Keycloak, Casdoor ; pas Dex). L'ID token de la connexion, gardé dans la session sur le serveur, est posté au fournisseur pour qu'il ne demande pas de confirmation. Nouvelle clé `login.logout-redirect-url`, route `/auth/oidc/{name}/logout/callback`, et `logout` dans `auth.oidc` de `GET /capabilities`. `DELETE /auth/session` ne change pas. Consultez [Se déconnecter chez le fournisseur](operations/authentication.md#se-déconnecter-chez-le-fournisseur).
- **`publishedBy` dans `index.json`** : chaque entrée de `versions` indique qui l'a publiée, pour qu'un client trouve les versions d'une personne sans lire chaque `release.json`. Un `index.json` écrit avant garde un `publishedBy` vide jusqu'à la prochaine publication de son produit. `release.json` et les entrées de `index.json` gagnent aussi `lastUpdatedBy`, `deletedAt` et `deletedBy`, réservés et toujours `null` pour l'instant. Voir [index.json](reference/index-json.md).
- **`GET /releases/search?publishedBy=`** : les versions publiées par un appelant, tous produits confondus, les plus récentes d'abord, paginées comme `/products/search`. Lues dans les fichiers `index.json`, publiques comme les autres lectures. Voir [Rechercher les versions d'un auteur](reference/api/products.md#rechercher-les-versions-dun-auteur).
- **Écritures avec le cookie de session** : un navigateur connecté peut envoyer et publier avec son cookie, avec le jeton anti-CSRF de sa session dans `X-CSRF-Token` (`csrfToken` de la connexion et de `/whoami`). Sans lui : `403` et un événement d'audit `csrf_refused`. Les origines autorisées peuvent écrire depuis un navigateur avec le cookie, jamais avec `Authorization`. Consultez [Écritures avec le cookie](operations/security.md#écritures-avec-le-cookie).
- **`GET /whoami`** : l'appelant authentifié (`method`, `name`, `subject`), toujours derrière des identifiants et sans effet ; les clients y vérifient leurs identifiants. `whoami` est un nom de produit réservé. Consultez [Qui suis-je](reference/api/index.md#qui-suis-je).
- **Tokens OAuth2** (`auth.type: oauth2`, alias `jwt`) : le serveur accepte les JWT des fournisseurs d'identité et des CI de confiance (Keycloak, Casdoor, Dex, GitLab CI, GitHub Actions…), listés dans `auth.oauth2.issuers`. Il vérifie localement la signature avec les clés publiques du fournisseur (trouvées par découverte, une URL JWKS ou un fichier PEM), l'émetteur, l'audience et l'expiration. Algorithmes asymétriques uniquement. Un fournisseur injoignable n'arrête pas le serveur. Consultez [OAuth2](operations/authentication.md#oauth2).
- **Les permissions sont appliquées** : `read`, `publish`, `delete` et `update-product`. Envoyer et publier demandent `publish` ; lire avec `--anonymous-read=false` demande `read`. Un appelant sans la permission reçoit `403 permission <nom> required` et un événement d'audit `permission_denied`. Le token d'upload les a toutes. Consultez [Permissions](operations/authentication.md#permissions).
- **Le journal d'audit indique pourquoi un token OAuth2 a été refusé** (`reason`), alors que le client reçoit un `401` générique.
- **`scripts/upload.sh --jwt-token T` et `--basic UTILISATEUR:MOT_DE_PASSE`** publient avec un token OAuth2 ou un utilisateur Basic au lieu du token d'upload.
- **Une nouvelle page [Authentification](operations/authentication.md)** rassemble toutes les méthodes, avec des configurations prêtes à l'emploi.

### Modifié

- **`auth.token.value` est l'emplacement recommandé du token d'upload.** `upload-token` fonctionne toujours comme raccourci, mais pourra être déprécié ; les deux dans le même fichier arrêtent le serveur. `LOCAL_REGISTRY_UPLOAD_TOKEN` ne change pas et l'emporte sur le fichier.
- **Le schéma `Bearer` est insensible à la casse** : `bearer <token>` est accepté.
- **`publishedBy` et le journal d'audit nomment l'appelant** : le `token_id` du token d'upload comme avant, `basic:<nom d'utilisateur>` pour un utilisateur, ou `oauth2:<émetteur>:<sub>` pour un token OAuth2 (champs d'audit `principal` et `email`).
- **Un utilisateur Basic sans `scopes` peut seulement lire.** Ajoutez `scopes: [read, publish]` aux utilisateurs qui publient. Une permission inconnue dans `scopes` arrête le serveur.
- **`GET /whoami` renvoie les permissions accordées** dans `scopes`, pour toutes les méthodes, token d'upload compris.

## 1.4.1

### Ajouté

- **`GET /products/search`** : recherche des produits par texte, mot-clé, label, owner, licence, dépréciation, pré-version et date de mise à jour, triés par nom, nom affiché ou date de mise à jour, avec une pagination par curseur (`limit`, `next`, et un en-tête `Link`). Voir [Rechercher des produits](reference/api/products.md#rechercher-des-produits).
- **`ReadIndex`** dans la bibliothèque Go : l'index tel que `GET /{product}/index` le sert.
- **Envoi de gros fichiers** : fichiers jusqu'à 1 Tio, envoyés en morceaux, plusieurs à la fois, avec reprise après une coupure réseau. localrectl l'utilise de lui-même. `GET /capabilities` indique aux clients ce que le serveur sait faire. Nouveaux réglages `max-chunked-upload-mb`, `max-upload-sessions`, `upload-session-ttl`, `upload-part-mb`. Voir [Publier de gros fichiers](guides/publish-large-files.md).
- `capabilities` est un nom de produit réservé.
- **Interface web** : un build avec l'interface web, `local-registry-ui` (binaire et archive) et les tags d'image `X.Y.Z-ui`, sert l'interface web sur le port `3000` à côté de l'API sur le port `8077`. Le build serveur seul ne change pas. Réglages `ui.*` dans le fichier de configuration, dont `ui.base-path` pour la servir sous un chemin, et `--disable-ui`. Voir [Interface web](operations/web-interface.md).
- **CORS** : `cors.allowed-origins` permet aux pages web de ces origines de lire l'API (`GET`, `HEAD`, sans cookies). Le build `-ui` autorise par défaut sa propre interface.

### Modifié

- **`/healthz` est silencieux** : une sonde réussie n'est loguée qu'au niveau debug, les sondes Kubernetes n'inondent plus les logs.
- **Les routes de lecture servent `index.json`.** `GET /products`, `GET /products/search` et `GET /{product}/index` lisent `<product>/index.json` au lieu de chaque `release.json`, environ cinq fois plus vite pour un produit de 50 versions. Elles reconstruisent toujours l'index quand le fichier manque ou ne correspond plus au disque : une version retirée ou un latest changé à la main apparaît immédiatement.

## 1.0.0-rc.3

### Ajouté

- **Le standard `local-registry/v1`.** Chaque version publiée a maintenant un `release.json` qui la décrit : produit, version, tag, commit, notes de version, et chaque fichier avec son type, son format, sa plateforme, sa taille, son sha256 et son URL de téléchargement. Chaque produit a un `index.json` avec sa fiche et toutes ses versions. Voir [Le standard local-registry/v1](concepts/standard-v1.md).
- **Routes de produit :** `GET /products`, `GET /{product}/index` et `GET /{product}/releases/{version}` (`latest` accepté). Voir [Routes de produit](reference/api/products.md).
- **La fiche produit, `registry.yaml`**, envoyée avec chaque version : nom affiché, description, responsables, liens, mots-clés, labels, instructions d'installation, dépréciation. Un schéma JSON est livré dans `schema/registry.schema.json`. Voir [Écrire registry.yaml](guides/write-registry-yaml.md).
- **Notes de version tirées de `CHANGELOG.md`** : le changelog de goreleaser (Conventional Commits) ou un fichier Keep a Changelog. Avec des titres de version, seule la section de la version publiée est lue. Voir [Écrire un changelog](guides/write-changelog.md).
- **Publication sans goreleaser.** `metadata.json`, `artifacts.json` et le fichier de checksums sont maintenant facultatifs. Sans fichier de checksums, la publication écrit `checksums.txt`. Sans `artifacts.json`, le type de chaque fichier est déduit de son nom. Voir [Publier des fichiers simples](guides/publish-plain-files.md).
- **`upload.sh` publie un répertoire** : `upload.sh --version v1.0.0 <product> <dir>` envoie chaque fichier du répertoire, avec son sha256, et la fiche produit.
- **Signatures** : les fichiers `*.sigstore.json` n'ont plus besoin d'une ligne dans le fichier de checksums.

### Modifié

- **`registry.yaml` est obligatoire** pour chaque publication. Sans lui, la publication répond `422 registry.yaml not uploaded`.
- **« Version group » devient « product »**, partout. Le champ `vcs` de la réponse de publication devient `product`, de même que le champ du journal d'audit. **Mettez à jour les clients qui lisent le champ `vcs`.** Les URL ne changent pas.
- **La dernière version est désignée par `<product>/release.json`**, une copie du `release.json` de la dernière version. `<product>/artifacts.json` est toujours écrit quand la dernière version en a un, et supprimé sinon. L'erreur `409 latest … is ambiguous` n'existe plus. Les versions publiées avant ce changement ne peuvent pas être la latest : publiez de nouveau. Voir [Latest](concepts/latest.md).
- **Noms réservés** : le produit `products`, les versions `release.json`, `index.json`, `artifacts.json` et `artifacts.goreleaser.json`, et les uploads nommés `release.json` ou `index.json` sont refusés en `400`.
- **`upload.sh` sous Windows** : les CR qu'ajoute un `jq.exe` natif sont retirés, ce qui corrige les `400 Bad Request` sous Git Bash, MSYS2 et Cygwin.
- **`upload.sh --root DIR` sans fichier** lit `DIR/dist/artifacts.json`, sinon publie `DIR` lui-même, au lieu du `dist/artifacts.json` du répertoire courant.

### Retiré

- Le flag `--require-product-file`, sa variable `LOCAL_REGISTRY_REQUIRE_PRODUCT_FILE` et sa clé `require-product-file` : la fiche produit est désormais toujours obligatoire. Retirez ce réglage de votre fichier de configuration, sinon le serveur refuse de démarrer (`unknown setting`).

### Déprécié

- `POST /releases/{version}` : il ne lit que le produit `gitlab`. Utilisez `POST /releases/{product}/{version}`.

### Sécurité

- **Go 1.27.3.** Les binaires et les images sont compilés avec Go 1.27.3, qui corrige [GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809).
- **Le fichier de checksums de chaque release est signé** (Sigstore, sans clé). Vérifiez-le avec la commande `cosign verify-blob` des notes de release.

## 1.0.0-rc.2

- Corrige le nom d'une variable d'environnement du pipeline de release. Aucun changement du serveur.

## 1.0.0-rc.1

Première pré-release.

- Routes de lecture : le catalogue, `artifacts.json` et `metadata.json` d'une version, les fichiers d'une version avec leurs URL de téléchargement, et le téléchargement des fichiers.
- Upload en deux temps : envoyer les fichiers, puis publier la version de façon atomique, avec contrôle des checksums, d'`artifacts.json` et de `metadata.json`.
- `artifacts.json` réécrit à la publication : chaque `path` devient l'URL de téléchargement du fichier.
- Token d'upload, quotas, purge du staging, journal d'audit, HTTPS, fichier de configuration et commande `config`.
- Archives de release pour Linux, macOS et Windows (amd64, arm64), et images conteneur sur GitHub Container Registry et Docker Hub.

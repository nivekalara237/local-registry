---
title: Ligne de commande
description: Toutes les commandes, options, variables d'environnement et clés de configuration du binaire Local Registry, avec ses codes de sortie.
sidebar_label: Ligne de commande
---

`local-registry` est un binaire unique. `serve` lance le serveur ; `config` affiche la configuration que `serve` utiliserait. Cette page liste tous les réglages ; [Configuration](../operations/configuration.md) explique comment les choisir.

## Commandes

| Commande | Effet |
| --- | --- |
| `serve` | Lance le serveur jusqu'à `SIGINT` ou `SIGTERM`. |
| `config` | Résout et valide la configuration exactement comme `serve`, affiche chaque réglage avec sa source, ne démarre rien. |
| `version` (ou `--version`, `-v`) | Affiche `local-registry v1.4.2 (go1.27.2, linux/amd64, commit 9c9d7664ceef)`. |
| `completion bash\|zsh\|fish\|powershell` | Affiche un script de complétion pour le shell. |
| `help [commande]` (ou `-h`, `--help`) | Aide. `serve --help` liste chaque option avec sa variable d'environnement et sa valeur par défaut. |

`local-registry` seul affiche l'aide.

```sh
local-registry serve --asset-path /srv/registry
local-registry config --config /etc/local-registry/config.yaml
```

## D'où viennent les réglages

Chaque réglage est pris dans la première source qui le définit :

1. l'option de la ligne de commande : `--port 9000` ;
2. la variable d'environnement : `LOCAL_REGISTRY_` + le nom de l'option en majuscules, `-` remplacé par `_` : `LOCAL_REGISTRY_PORT=9000` ;
3. le fichier YAML donné par `--config` (ou `LOCAL_REGISTRY_CONFIG`) : `port: 9000` ;
4. la valeur par défaut.

Les options s'écrivent `--port 8077` ou `--port=8077` ; un seul tiret (`-port`) est refusé. Un booléen prend `=` : `--disable-generate-token=false`.

## Réglages

| Option | Variable d'environnement | Défaut | Description |
| --- | --- | --- | --- |
| `--config` | `LOCAL_REGISTRY_CONFIG` | — | Fichier de configuration YAML. Aucun fichier n'est lu sans elle. |
| `--asset-path` | `LOCAL_REGISTRY_ASSET_PATH` | **obligatoire** | Racine de toutes les données ; doit être un répertoire existant. Le répertoire courant n'est jamais pris par défaut. |
| `--address` | `LOCAL_REGISTRY_ADDRESS` | `localhost` | Adresse d'écoute ; `0.0.0.0` pour toutes les interfaces. |
| `--port` | `LOCAL_REGISTRY_PORT` | `8077` | Port d'écoute, de 0 à 65535 ; `0` choisit un port libre. |
| `--tls-cert` | `LOCAL_REGISTRY_TLS_CERT` | — | Certificat PEM (chaîne). Avec `--tls-key`, le serveur ne parle plus que HTTPS. |
| `--tls-key` | `LOCAL_REGISTRY_TLS_KEY` | — | Clé privée PEM. Les deux réglages TLS ou aucun. |
| `--max-upload-mb` | `LOCAL_REGISTRY_MAX_UPLOAD_MB` | `200` | Plus gros fichier déposé, en Mio. `0` ou moins vaut 200. |
| `--max-version-mb` | `LOCAL_REGISTRY_MAX_VERSION_MB` | `2048` | Octets en staging par version, en Mio. `0` : pas de limite. |
| `--max-version-files` | `LOCAL_REGISTRY_MAX_VERSION_FILES` | `100` | Fichiers en staging par version. `0` : pas de limite. |
| `--max-staging-mb` | `LOCAL_REGISTRY_MAX_STAGING_MB` | `10240` | Octets en staging pour toutes les versions ensemble, en Mio. `0` : pas de limite. |
| `--min-free-mb` | `LOCAL_REGISTRY_MIN_FREE_MB` | `1024` | Espace disque qu'un dépôt doit laisser libre, en Mio. `0` : pas de contrôle. |
| `--staging-ttl` | `LOCAL_REGISTRY_STAGING_TTL` | `24h` | Purge les versions en staging inactives depuis cette durée. Une durée Go : `0` (jamais) ou au moins `1h`. |
| `--max-chunked-upload-mb` | `LOCAL_REGISTRY_MAX_CHUNKED_UPLOAD_MB` | `1048576` | Plus gros fichier d'un [envoi de gros fichier](../guides/publish-large-files.md), en Mio (1 Tio). |
| `--max-upload-sessions` | `LOCAL_REGISTRY_MAX_UPLOAD_SESSIONS` | `32` | Gros envois en cours en même temps, pour tout le registre. |
| `--upload-session-ttl` | `LOCAL_REGISTRY_UPLOAD_SESSION_TTL` | `0` | Durée de conservation d'un gros envoi interrompu. `0` : autant que `staging-ttl`. Sinon au moins `1h`. |
| `--upload-part-mb` | `LOCAL_REGISTRY_UPLOAD_PART_MB` | `64` | Taille des morceaux d'un gros fichier, en Mio. La valeur par défaut convient à la plupart des réseaux. |
| `--audit-log` | `LOCAL_REGISTRY_AUDIT_LOG` | `<asset-path>/bin.local/audit.log` | Fichier du journal d'audit. Refusé dans `bin.local/assets/` ou `assets/`, qui sont téléchargeables. |
| `--public-url` | `LOCAL_REGISTRY_PUBLIC_URL` | — | Adresse par laquelle les clients joignent le serveur, comme `https://registry.corp.example` (un préfixe de chemin est permis). Rend absolues les URL de téléchargement écrites par le serveur. Vide : URL relatives. |
| `--disable-generate-token` | `LOCAL_REGISTRY_DISABLE_GENERATE_TOKEN` | `true` | `=false` : génère un jeton de dépôt aléatoire au démarrage quand aucun n'est configuré. |
| `--debug` | `LOCAL_REGISTRY_DEBUG` | `false` | Écrit des messages de debug sur la sortie d'erreur : opérations de stockage, progression des uploads et des téléchargements. Jamais dans le journal d'audit. Consultez [Supervision](../operations/monitoring.md#sortie-de-debug). |
| `--anonymous-read` | `LOCAL_REGISTRY_ANONYMOUS_READ` | `true` | `false` : toute lecture exige des identifiants qui portent la permission `read`, sauf `/healthz`, `/livez`, `/capabilities` et `/registry/json-schema`. Consultez [Protéger les lectures](../operations/security.md#protéger-les-lectures). |
| `--disable-ui` | `LOCAL_REGISTRY_DISABLE_UI` | `false` | `true` : ne démarre pas l'interface web, même dans le build `-ui`. Les autres réglages de l'interface sont uniquement dans le [fichier de configuration](#interface-web-et-cors). |
| `--storage-type` | `LOCAL_REGISTRY_STORAGE_TYPE` | `disk` | Où sont rangées les versions publiées : `disk` (l'asset path) ou `s3` (un bucket). |
| `--storage-staging` | `LOCAL_REGISTRY_STORAGE_STAGING` | `local` pour `disk` | Où les fichiers déposés attendent leur publication : `local` (l'asset path) ou `remote` (le stockage de `storage-type`). `remote` exige un stockage objet. |
| `--storage-bucket` | `LOCAL_REGISTRY_STORAGE_BUCKET` | — | Bucket de `storage-type: s3` ; obligatoire avec lui. |
| `--storage-prefix` | `LOCAL_REGISTRY_STORAGE_PREFIX` | — | Préfixe des clés dans le bucket, par exemple `registry/`. |
| `--storage-cache-ttl` | `LOCAL_REGISTRY_STORAGE_CACHE_TTL` | `5m` | Avec un bucket, durée pendant laquelle la liste des produits et les index sont gardés en mémoire. `0` : pas de cache. Le disque n'est jamais mis en cache. |
| `--storage-downloads` | `LOCAL_REGISTRY_STORAGE_DOWNLOADS` | `proxy` | Comment les fichiers d'un bucket sont téléchargés : `proxy`, le serveur les transmet ; `redirect`, le serveur répond `302` vers une URL du bucket signée pour `storage-signed-url-ttl`, et le client télécharge depuis le bucket. `redirect` exige `storage-type: s3`. Consultez [Téléchargements signés](#téléchargements-signés). |
| `--storage-signed-url-ttl` | `LOCAL_REGISTRY_STORAGE_SIGNED_URL_TTL` | `5m` | Avec `redirect`, durée de validité d'une URL signée, de `1m` à `168h`. Un téléchargement commencé avant la fin continue après. |
| `--storage-s3-region` | `LOCAL_REGISTRY_STORAGE_S3_REGION` | `AWS_REGION` ou le profil AWS | Région du bucket, par exemple `eu-west-3`. |
| `--storage-s3-endpoint` | `LOCAL_REGISTRY_STORAGE_S3_ENDPOINT` | AWS | Endpoint d'un stockage compatible S3, par exemple `http://minio:9000`. |
| `--storage-s3-public-endpoint` | `LOCAL_REGISTRY_STORAGE_S3_PUBLIC_ENDPOINT` | `storage-s3-endpoint` | Endpoint écrit dans les URLs signées, quand les clients joignent le bucket à une autre adresse que le serveur (`http://minio:9000` dans Docker, `https://files.example.com` à l'extérieur). |
| `--storage-s3-path-style` | `LOCAL_REGISTRY_STORAGE_S3_PATH_STYLE` | `false` | `true` : adresse le bucket en `<endpoint>/<bucket>` (MinIO et certains stockages compatibles). |
| *(pas d'option)* | `LOCAL_REGISTRY_UPLOAD_TOKEN` | — | Jeton de dépôt ; clé de configuration `auth.token.value` (ou `upload-token`). Vide, sans utilisateurs Basic : dépôt désactivé (`403`). |

Les quotas sont expliqués dans [Quotas et staging](../operations/quotas-and-staging.md).

**S3.** Aucun réglage ne contient d'identifiant : ils viennent de la chaîne par défaut du SDK AWS (`AWS_ACCESS_KEY_ID` et `AWS_SECRET_ACCESS_KEY`, `AWS_PROFILE`, rôle IAM). Pour une autorité de certification privée, définissez `AWS_CA_BUNDLE`. Les identifiants ont besoin de `s3:ListBucket` sur le bucket, et de `s3:GetObject`, `s3:PutObject` et `s3:DeleteObject` sur ses clés : sans `s3:ListBucket`, S3 répond `403` au lieu de `404` pour une clé absente, et toute recherche échoue. Au démarrage, le serveur vérifie que le bucket est joignable et, quand le dépôt est activé, qu'il accepte les écritures ; sinon il s'arrête avec le code `1`. L'asset path contient toujours les fichiers en cours de réception et le journal d'audit.

Avec un bucket, le serveur fait confiance aux `index.json` qu'il a écrits, garde la liste des produits et les index en mémoire pendant `storage-cache-ttl`, et vide ce cache à chaque publication. Il suit aussi les fichiers en staging en mémoire pour les quotas, au lieu de lister le staging à chaque dépôt. Une modification faite à la main dans le bucket (une restauration, une version retirée) apparaît au plus tard après `storage-cache-ttl`, ou tout de suite après un redémarrage.

### Téléchargements signés

Avec `storage-downloads: redirect`, les routes de fichiers (`/{product}/artifacts/{version}/files/{name}`, `/assets/binary/…`) vérifient la requête comme en mode `proxy` (version publiée, fichier public), puis :

| Requête | Réponse |
| --- | --- |
| `GET` | `302 Found` vers une URL du bucket signée pour `storage-signed-url-ttl`, avec `Cache-Control: no-store`. Le bucket envoie le fichier, sous son nom (`Content-Disposition`). |
| `GET` avec `Range` | `302` : le client renvoie `Range` au bucket, qui répond `206`. |
| `GET` avec `If-None-Match` ou `If-Modified-Since` qui correspond | `304`, par le serveur : rien ne sort du bucket. |
| `HEAD` | `200` avec la taille et les en-têtes du fichier, par le serveur : une URL signée pour `GET` n'accepte pas `HEAD`. |
| Un fichier absent | `404`, par le serveur. |

Les URLs de `release.json` ne changent pas : elles désignent le serveur, qui redirige. Le serveur ne transporte plus les octets, et la limite d'inactivité de 20 secondes ne s'applique plus. La sortie de données du bucket est facturée de la même façon.

- **Les clients doivent suivre les redirections** : `curl -L`, `wget` et les clients Go le font. Go et curl retirent l'en-tête `Authorization` quand une redirection change d'hôte : le jeton de dépôt n'est jamais envoyé au bucket.
- **Les clients doivent joindre le bucket.** S'ils le joignent à une autre adresse que le serveur, définissez `storage-s3-public-endpoint`.
- **Une URL signée donne accès au fichier jusqu'à son expiration** : le serveur ne la journalise jamais, mais elle peut apparaître dans les logs d'un proxy. Elle contient l'access key ID, jamais le secret. Gardez une durée courte.
- **Identifiants temporaires** (rôle IAM, SSO) : une URL signée expire avec la session qui l'a signée, même avant sa durée.

Chaque objet écrit par le serveur porte son SHA-256 dans la métadonnée `x-amz-meta-sha256` : un fichier envoyé en plusieurs parties n'a pas de checksum SHA-256 complet dans S3, et la publication lit la métadonnée au lieu de télécharger le fichier pour le hacher. Les copies à l'intérieur du bucket la conservent ; une copie faite à la main doit la conserver aussi (`aws s3 cp` le fait par défaut), sinon la prochaine publication de ce fichier le télécharge une fois. Les fichiers de plus de 512 Mio sont copiés en plusieurs parties, 4 à la fois.

**Chemins.** `config`, `asset-path`, `tls-cert`, `tls-key` et `audit-log` développent `$VAR`, `${VAR}`, `~` et `~/`, quelle que soit leur source : utile là où aucun shell ne tourne (fichier de configuration, unité systemd, apostrophes). Une variable non définie est une erreur, pas une chaîne vide ; `~user` est refusé. Un chemin relatif est résolu depuis le répertoire courant, pas depuis le répertoire du fichier de configuration.

## Interface web et CORS

Ces réglages ne se lisent que dans le fichier de configuration : ils n'ont ni option ni variable d'environnement. Ils sont expliqués dans [Interface web](../operations/web-interface.md).

| Clé | Défaut | Description |
| --- | --- | --- |
| `ui.enable` | `true` | `false` : le build `-ui` ne sert que l'API. `--disable-ui` l'emporte. |
| `ui.host` | `address` | Adresse d'écoute de l'interface. |
| `ui.port` | `3000` | Port de l'interface, de 1 à 65535, différent de `port`. |
| `ui.base-path` | `/` | Chemin sous lequel l'interface est servie, comme `/registry` : le `VITE_BASE_PATH` avec lequel elle a été construite. Voir [Chemin de base](../operations/web-interface.md#chemin-de-base). |
| `ui.public-url` | `http://localhost:<ui.port>` | Origine de l'interface dans le navigateur, sans le chemin de base, autorisée par défaut par l'API. |
| `ui.api-url` | `public-url`, sinon `http://localhost:<port>` | Adresse de l'API appelée par l'interface. |
| `cors.allowed-origins` | l'origine de l'interface quand elle tourne, sinon aucune | Origines de navigateur autorisées à lire l'API (`GET`, `HEAD`). `*` est refusé. |

Un binaire serveur seul ignore les réglages `ui.*`, à part la vérification de leur format.

## Fichier de configuration

Les mêmes clés que les options, plus les clés imbriquées `ui`, `cors` et `auth`, et `upload-token`. Une clé inconnue, comme une faute de frappe, est refusée.

```yaml
# /etc/local-registry/config.yaml (chmod 600 : il contient le jeton)
asset-path: /srv/registry
address: 0.0.0.0
port: 8443
tls-cert: /etc/local-registry/fullchain.pem
tls-key: /etc/local-registry/privkey.pem
public-url: https://registry.corp.example:8443
max-version-mb: 4096
staging-ttl: 48h
audit-log: /var/log/local-registry/audit.log
auth:
  token:
    value: change-me
ui:
  public-url: https://ui.corp.example
  api-url: https://registry.corp.example:8443
```

## Authentification

Seul le fichier de configuration contient la section `auth`, à part le jeton, que `LOCAL_REGISTRY_UPLOAD_TOKEN` peut aussi donner.

| Clé | Défaut | Description |
| --- | --- | --- |
| `auth.type` | `token` | `token` : le jeton de dépôt seul. `basic` : les utilisateurs ci-dessous, plus le jeton s'il est défini. `oauth2` (alias `jwt`) : les tokens des émetteurs ci-dessous, plus le jeton de dépôt s'il est défini. `oidc` : comme `oauth2`, plus la connexion de l'interface web auprès des émetteurs qui ont un bloc `login` ; exige `auth.session.enable`. <Soon /> `ldap` n'est pas encore implémenté. |
| `auth.token.value` | — | Le jeton de dépôt. Recommandé plutôt que `upload-token`, qui reste un raccourci et pourra être déprécié. |
| `auth.basic.users` | — | Liste de `username`, `password` (base64, voir ci-dessous) et `scopes` (ou `permissions` : une liste, ou `read,publish`). Sans scopes, l'utilisateur peut seulement lire. `${VAR}` est développé dans `password`. |
| `auth.basic.file` | — | Fichier d'utilisateurs : `.csv` (`username,password,scopes`), `.json` ou `.yaml`. `${VAR}` est développé. |
| `auth.oauth2.issuers` | — | Les émetteurs de confiance : `name`, `issuer`, `audience` (obligatoires), `jwks-url` ou `public-key-file` (sinon découverte), `algorithms`, `claims`, `permissions`, `required-claims`. `${VAR}` est développé dans `public-key-file`. Consultez [OAuth2](../operations/authentication.md#oauth2). |
| `auth.oauth2.issuers[].login` | — | Avec `auth.type: oidc`, la connexion des personnes auprès de cet émetteur : `client-id` et `client-secret` (obligatoires ; `${VAR}` est développé dans le secret), `label`, `scopes` (défaut `openid, email, profile`), `redirect` (défaut `true`), `self-login` (défaut `false`), `redirect-url` (défaut `public-url` + `/auth/oidc/<name>/callback`), `logout-redirect-url` (défaut `public-url` + `/auth/oidc/<name>/logout/callback`). Consultez [OIDC](../operations/authentication.md#oidc). |
| `auth.oauth2.clock-skew` | `60s` | Tolérance sur les dates d'un token. |
| `auth.oauth2.jwks-refresh` | `1h` | Fréquence à laquelle les clés des émetteurs sont récupérées à nouveau. |
| `auth.oauth2.token.scheme`, `auth.oauth2.token.max-size` | `Bearer`, `16384` | Le schéma `Authorization` des tokens, et le plus long token lu, en octets. |
| `auth.session.enable` | `false` | Sessions de connexion : un navigateur se connecte une fois, puis utilise un cookie. Exigé par `auth.type: oidc`. Consultez [Sessions de connexion](../operations/security.md#sessions-de-connexion). |
| `auth.session.idle-timeout` | `1h` | Termine une session inutilisée depuis cette durée. |
| `auth.session.absolute-timeout` | `24h` | Termine une session cette durée après la connexion, même active. |
| `auth.session.max-per-user` | `10` | Sessions par appelant ; au-delà, une nouvelle connexion supprime la plus ancienne. |
| `auth.oidc` | — | Acceptée, ignorée : la connexion se configure dans `auth.oauth2.issuers[].login`. |
| `auth.ldap` | — | <Soon /> Acceptée, pas lue : préparée pour plus tard. |

Un mot de passe Basic est stocké **encodé en base64, pas hashé** : `printf '%s' 'le-mot-de-passe' | base64`. Les permissions (`read`, `publish`, `delete`, `update-product`) sont vérifiées : un nom inconnu arrête le serveur. Consultez [Authentification](../operations/authentication.md).

## Jeton de dépôt

Le jeton est lu dans `LOCAL_REGISTRY_UPLOAD_TOKEN`, sinon dans `auth.token.value`, sinon dans la clé `upload-token`. Il n'y a pas d'option `--upload-token` : elle apparaîtrait dans la liste des processus.

| Situation | Effet |
| --- | --- |
| Ni jeton, ni utilisateurs Basic, ni émetteur OAuth2 | Les routes de dépôt répondent `403`. Le démarrage affiche `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled` sur stderr. |
| Jeton ou mots de passe dans un fichier lisible par d'autres utilisateurs | Le démarrage avertit `warning: <file> holds the upload token or passwords but is readable by other users (mode <mode>): chmod 600 <file>` (`holds passwords` pour un fichier d'utilisateurs). |
| Jeton ou utilisateurs définis, serveur à l'écoute sur une adresse autre que loopback, sans TLS | Le démarrage avertit `warning: upload is enabled on <address> without TLS: the token or the passwords travel in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)` et démarre quand même, pour un reverse proxy TLS. |

Le jeton n'est jamais affiché ni journalisé. Les journaux et le journal d'audit montrent son `token_id` : les 12 premiers chiffres hexadécimaux de son sha256.

```sh
printf %s "$LOCAL_REGISTRY_UPLOAD_TOKEN" | shasum -a 256 | cut -c1-12
```

### Jeton généré

Avec `--disable-generate-token=false` et aucun jeton configuré, `serve` tire un jeton aléatoire (32 octets, 64 chiffres hexadécimaux) et l'affiche sur **stdout uniquement**, avant la bannière. Il n'est enregistré nulle part et change à chaque démarrage.

```
Upload token: 9f2c4e…
  generated for this run only and saved nowhere: it changes at each start (token_id 4ae3c36ce073)
```

Avec un jeton configuré, rien n'est généré, le jeton configuré reste en usage, et stderr affiche :

```
WARN upload token generation skipped: a token is already configured (env LOCAL_REGISTRY_UPLOAD_TOKEN) and stays in use; unset LOCAL_REGISTRY_UPLOAD_TOKEN and upload-token to get a generated one, or drop --disable-generate-token=false
```

> [!WARNING]
> systemd (`journalctl`), Docker, Kubernetes et les exécuteurs de CI peuvent conserver stdout. Dans ces cas, configurez plutôt un jeton fixe.

## Sortie de `config`

```sh
LOCAL_REGISTRY_MAX_VERSION_FILES=50 local-registry config --config /etc/local-registry/config.yaml --staging-ttl 48h
```

```
SETTING                 VALUE                               SOURCE
config                  /etc/local-registry/config.yaml     flag
asset-path              /srv/registry                       config file
address                 localhost                           default
port                    8443                                config file
tls-cert                -                                   default
tls-key                 -                                   default
max-upload-mb           200                                 default
max-version-mb          2048                                default
max-version-files       50                                  env LOCAL_REGISTRY_MAX_VERSION_FILES
max-staging-mb          10240                               default
min-free-mb             1024                                default
staging-ttl             48h0m0s                             flag
audit-log               /srv/registry/bin.local/audit.log   default
public-url              https://registry.corp.example        config file
disable-generate-token  true                                default
upload-token            set (token_id e2186dbdb1bb)         config file
debug                   false                               default
anonymous-read          true                                default
storage-type            disk                                default
storage-staging         local                               default
storage-bucket          -                                   default
storage-prefix          -                                   default
storage-cache-ttl       5m0s                                default
storage-downloads       proxy                               default
storage-signed-url-ttl  5m0s                                default
storage-s3-region       -                                   default
storage-s3-endpoint     -                                   default
storage-s3-public-endpoint -                                default
storage-s3-path-style   false                               default
disable-ui              false                               default
ui.enable               true                                default
ui.host                 localhost                           default
ui.port                 3000                                default
ui.base-path            /                                   default
ui.public-url           -                                   default
ui.api-url              -                                   default
cors.allowed-origins    -                                   default
auth.type               token                               default
mode                    server-only                         this binary holds no web interface
```

`-` signifie vide. La dernière ligne, `mode`, indique si l'interface web démarre (`with-ui`) ou non (`server-only`), et pourquoi. Dans le build `-ui`, `ui.public-url`, `ui.api-url` et `cors.allowed-origins` affichent les valeurs calculées à partir des défauts. `upload-token` vaut `not set: upload disabled`, `set (token_id …)`, `generated at startup, printed on stdout only` ou `set (token_id …); generation skipped`. Le jeton lui-même n'est jamais affiché. Sa source peut valoir `config file (auth.token.value)`. Avec `auth.type: basic`, `auth.basic.users` liste les noms d'utilisateurs (`2: alice, bob`) et `auth.basic.file` le fichier d'utilisateurs. Avec une section `auth.oauth2`, une ligne par émetteur : `auth.oauth2.issuers[<nom>]` avec l'URL de l'émetteur, ses audiences, l'origine de ses clés et ses algorithmes ; avec un bloc `login`, une ligne `auth.oauth2.issuers[<nom>].login` avec son client id, l'état de la redirection (et son callback) et du self-login, et ses scopes, jamais son secret. Une section `auth.oidc` affiche `set, not read: configure the login of an issuer in auth.oauth2.issuers[].login`, une section `auth.ldap` `set, not read: not implemented yet`. Aucun mot de passe n'est affiché.

## Erreurs de configuration

Toute erreur arrête le programme avant son démarrage, avec le code de sortie `2`, `Error: <message>` et `Run '<command> --help' for usage.` sur stderr.

| Message | Cause |
| --- | --- |
| `asset-path is required (--asset-path, LOCAL_REGISTRY_ASSET_PATH or asset-path in the config file)` | Pas de répertoire de données. |
| `asset-path <dir> is not an existing directory` | Répertoire absent, ou c'est un fichier. |
| `<setting>: environment variable <X> is not set` | Un chemin utilise une variable non définie. |
| `<setting>: <path>: only ~ and ~/ are expanded, not ~user` | `~user` n'est pas pris en charge. |
| `port <n> is out of range 0-65535` | Port invalide. |
| `tls-cert and tls-key go together` | Un seul des deux est défini. |
| `<setting> cannot be negative` | Un quota négatif. |
| `staging-ttl must be 0 or at least 1h0m0s` | La purge pourrait supprimer un dépôt en cours : un dépôt peut durer 30 minutes. |
| `upload-session-ttl must be 0 or at least 1h0m0s: a part may take 30 min` | Un morceau peut prendre jusqu'à 30 minutes : un délai plus court pourrait supprimer un envoi en cours. |
| `upload-part-mb must be at least 1` (de même pour `max-chunked-upload-mb`, `max-upload-sessions`) | Utilisez une valeur de 1 ou plus. |
| `audit-log <file> would be downloadable: put it outside bin.local/assets and assets` | Journal d'audit dans une arborescence publique. |
| `public-url "<url>" must be an http or https URL with no user, query or fragment, such as https://registry.corp.example` | `--public-url` invalide. |
| `<setting>: "<value>" is not a whole number` | Nombre illisible dans l'environnement ou le fichier. |
| `staging-ttl: "<value>" is not a duration such as 90m or 24h` | Durée illisible. |
| `disable-generate-token: "<value>" is not true or false` | Booléen illisible. |
| `storage-type "<value>" is not supported yet: use disk or s3` | Seuls `disk` et `s3` existent pour l'instant. |
| `storage-type s3 needs storage-bucket` | Indiquez le bucket. |
| `storage-bucket, storage-prefix and storage-s3-* need storage-type s3` | Sans `storage-type: s3`, les versions iraient sur le disque. |
| `storage-s3-endpoint "<value>" must be an http or https URL, …` | Écrivez le schéma, par exemple `http://minio:9000`. |
| `storage-downloads=redirect needs storage-type s3: …` | Le disque ne sait pas signer d'URL : gardez `proxy`. |
| `storage-signed-url-ttl must be between 1m and 168h, …` | S3 signe des URLs pour 7 jours au plus. |
| `storage-staging must be local or remote, not "<value>"` | Staging inconnu. |
| `storage-staging=remote needs an object storage: with storage-type disk, use local` | Un staging distant sur le disque serait l'asset path lui-même. |
| `ui.port <n> is out of range 1-65535` | Port de l'interface invalide. |
| `ui.port <n> is the port of the API: choose another one` | L'interface et l'API ne peuvent pas partager un port. |
| `ui.base-path: "<path>" must be a path such as /registry: …` | Un espace, un accent, `?`, `#`, un segment vide (`a//b`), `.` ou `..`. |
| `ui.public-url: "<url>" must be an origin such as https://ui.example.com: …` | Indiquez seulement le schéma et l'hôte, sans chemin. |
| `ui.api-url "<url>" must be an http or https URL with no user, query or fragment, …` | Adresse de l'API invalide. |
| `cors.allowed-origins: "<origin>" must be an origin such as https://ui.example.com: …` | `*`, un chemin, ou un schéma manquant. |
| `config file <file>: unknown setting "<key>"` | Clé inconnue dans le fichier. |
| `upload-token and auth.token.value are both set in the configuration file: keep auth.token.value` | Deux jetons dans le même fichier. |
| `auth: <raison>` | Une section `auth` invalide : une clé inconnue (comme `password_hash` dans un utilisateur), `auth.type "<x>"` inconnu ou `not implemented yet`, `basic: no user configured`, `user "<nom>" is defined twice`, `username "<nom>" contains ':'`, `the password of user "<nom>" is not standard base64`, `unknown permission "<x>"`, ou un fichier d'utilisateurs absent, illisible ou d'extension inconnue. |
| `auth.type oauth2 needs auth.oauth2.issuers`, `auth.oauth2.issuers[<nom>]…: <raison>` | Un émetteur invalide : `audience` manquante, `issuer` utilisé deux fois, http simple vers un autre hôte que `localhost`, un algorithme comme `HS256`, `jwks-url` et `public-key-file` ensemble, une entrée de `permissions` qui n'accorde rien. Tous les problèmes sont listés d'un coup. |
| `auth.type oidc needs a login block on one issuer of auth.oauth2.issuers`, `auth.type oidc needs login sessions: set auth.session.enable: true`, `auth.oauth2.issuers[].login is read with auth.type oidc only …`, `auth.oauth2.issuers[<nom>].login…: <raison>` | Une connexion invalide : `client-id` ou `client-secret` absent, un `client-id` absent de l'`audience`, `redirect` et `self-login` tous deux désactivés, une connexion par redirection sans `public-url` ni `redirect-url`, un callback en http simple vers un autre hôte que `localhost`. |
| `anonymous-read=false needs credentials to read with: …` | Personne ne pourrait lire : définissez un jeton, des utilisateurs Basic ou des émetteurs OAuth2. |
| `config file <file>: <reason>` | Fichier absent, illisible ou YAML invalide. |
| `unknown flag: --<x>`, `unexpected argument "<x>" for "local-registry serve"`, `unknown command "<x>" for "local-registry"` | Erreur de ligne de commande. |

## HTTPS

Avec `--tls-cert` et `--tls-key`, le serveur ne parle que HTTPS : TLS 1.2 ou plus, HTTP/2. Une requête HTTP en clair reçoit `400 Client sent an HTTP request to an HTTPS server.` Le certificat est chargé au démarrage ; une paire invalide fait sortir avec le code `1` (`Error: loading TLS certificate: …`). Redémarrez le serveur pour le changer. Consultez [Sécurité](../operations/security.md).

## Sortie

Au démarrage, sur stdout :

```
           ▗▄██▄▖
       ▗▄▟████████▙▄▖
    ▄▄████████████████▄▄
▗▄▟██████████████████████▙▄▖
▄▛▀██████████████████████▀▜▄
███▙▄▀▜██████████████▛▀▄▞▀ ▐
███████▄▞▀████████▀▚▄▀▘    ▐
██████████▙▄▀▜▛▀▄▞▀  ▄▟▄▖  ▐    Local Registry
█████████████▌▐▀ ▗▄█████▀▄ ▐    Self-hosted registry
█████████████▌▐  ▙▄▀█▀▄▟██ ▐
█████████████▌▐  ███▐█████ ▐
█████████████▌▐  ███▐████▛ ▐
▝▀▜██████████▌▐  ▀▜█▐█▀▘▄▖▀▘
    ▝▀███████▌▐     ▗▄▀▘
        ▀▜███▌▐  ▄▞▀
           ▝▀▌▐▀▘

Listen      : https://0.0.0.0:8443
Start At    : 2026-10-10 10:56:12.091998 +0200 CEST m=+0.003639167
Assets Path : /srv/registry
```

Dans un terminal, le logo est en couleurs ; il est en texte simple quand la sortie standard n'est pas un terminal (`docker logs`, un fichier, un pipe), quand `NO_COLOR` est défini, ou quand `TERM` vaut `dumb`.

`Listen` montre le schéma et l'adresse réellement utilisés. Ensuite, une ligne par requête sur stderr :

```
2026/10/10 10:56:15 INFO request method=PUT path=/bridge/artifacts/v1.4.2/files/metadata.json status=201 bytes=112 duration=6.7ms remote=10.0.4.12
```

`remote` est le pair TCP. `forwarded_for` est ajouté quand la requête porte `X-Forwarded-For`, tel qu'envoyé : il n'est pas considéré comme fiable. Une requête en échec ajoute une ligne `WARN` (4xx) ou `ERROR` (5xx) avec la cause exacte ; le client ne reçoit que le message documenté pour la route.

## Codes de sortie

| Situation | Code de sortie |
| --- | --- |
| `SIGINT` ou `SIGTERM` : n'accepte plus de connexions, laisse 10 s aux requêtes en cours, s'arrête | `0` |
| Requêtes encore en cours après 10 s à l'arrêt (`Error: context deadline exceeded`) | `1` |
| Port occupé, mauvaise adresse, paire TLS invalide, journal d'audit impossible à ouvrir | `1` |
| Erreur de commande ou de configuration | `2` |

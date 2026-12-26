---
title: Dépannage
description: Symptômes, causes et corrections des problèmes rencontrés en exploitant Local Registry et en y publiant.
---

Repérez d’abord le problème rencontré dans les sections ci-dessous. Dans chaque tableau, cherchez le message affiché, puis lisez sa cause et la correction proposée.

Pour retrouver un message par route, consultez la [référence des erreurs](reference/errors.md).

> [!TIP]
> Deux commandes répondent à la plupart des questions. `local-registry config` montre chaque réglage et sa provenance. La sortie d'erreur du serveur donne la cause exacte de chaque requête en échec, sur une ligne `WARN` ou `ERROR`.

## Le serveur ne démarre pas

| Symptôme | Cause | Correction |
| --- | --- | --- |
| `Error: asset-path is required (…)`, code `2` | Aucun asset path configuré. Le serveur n'utilise jamais le répertoire de travail par défaut. | Réglez `--asset-path`, `LOCAL_REGISTRY_ASSET_PATH` ou `asset-path`. |
| `Error: asset-path <dir> is not an existing directory` | Le répertoire n'existe pas, ou c'est un fichier. | Créez-le, avec l'utilisateur du service comme propriétaire. |
| `Error: config file <file>: unknown setting "…"` | Une faute de frappe ou une clé imbriquée dans le fichier de configuration. | Corrigez la clé. Les noms sont ceux des flags. |
| `Error: unknown flag: --port` | Le flag a été donné avant la commande. | Placez les flags après `serve` : `local-registry serve --port 9000`. |
| `Error: unexpected argument "false"` | Un flag booléen écrit avec une espace. | Écrivez `--disable-generate-token=false`. |
| `bind: address already in use`, code `1` | Un autre processus écoute sur le port. | Trouvez-le avec `lsof -i :8077`, ou changez `--port`. |
| `Error: loading TLS certificate: …`, code `1` | Un fichier manquant, ou une clé qui ne correspond pas au certificat. | Vérifiez les deux chemins, et que la clé appartient au certificat. |
| `Error: … staging-ttl must be 0 or at least 1h0m0s` | Le TTL est trop court pour un upload de 30 minutes. | Utilisez `0` ou au moins `1h`. |
| Un réglage a une valeur inattendue | Une variable `LOCAL_REGISTRY_*` oubliée l'emporte sur le fichier. Dans un conteneur, l'image règle l'asset path, l'adresse et le port. | Lancez `local-registry config` : la colonne `SOURCE` montre d'où vient chaque valeur. |

## Authentification

| Symptôme | Cause | Correction |
| --- | --- | --- |
| `403 upload is disabled: no token configured` | Le serveur n'a pas de token d'upload. Le démarrage a affiché `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled`. | Réglez `LOCAL_REGISTRY_UPLOAD_TOKEN` ou `auth.token.value` pour le serveur, puis redémarrez. Vérifiez avec `local-registry config`. |
| `401 invalid or missing bearer token` | Token faux, en-tête faux, ou token changé sans redémarrage. Avec `auth.type: oauth2`, un token OAuth2 refusé. | Envoyez exactement `Authorization: Bearer <token>`, sans espace ni retour à la ligne en trop. Comparez les `token_id` : voir [Token](operations/authentication.md#token). Pour un token OAuth2, le champ `reason` de `auth_failed` dans le journal d'audit donne la raison : voir [Quand un token est refusé](operations/authentication.md#quand-un-token-est-refusé). |
| `401 invalid or missing credentials: send Basic or Bearer` | `auth.type: basic` : mauvais nom d'utilisateur ou mot de passe. Ou le mot de passe stocké est le base64 d'un autre texte, souvent du mot de passe suivi d'un saut de ligne (`echo` au lieu de `printf`). | Réencodez le mot de passe avec `printf '%s' 'le-mot-de-passe' \| base64` et redémarrez. |
| `401` sur une lecture (`GET`) | Le serveur tourne avec `--anonymous-read=false`. | Envoyez des identifiants. `/healthz`, `/livez`, `/capabilities` et `/registry/json-schema` restent publics. |
| `403 permission publish required` (ou `read`) | Les identifiants sont valides, mais n'ont pas cette permission. Un utilisateur Basic sans `scopes`, ou un token OAuth2 sans rôle correspondant, peut seulement lire. | Ajoutez la permission aux `scopes` de l'utilisateur, ou au bloc `permissions` de l'émetteur, et redémarrez. `/whoami` montre les permissions accordées. Voir [Permissions](operations/authentication.md#permissions). |
| Un token OAuth2 reçoit `401`, `audit.log` indique `audience mismatch` | Le token a été émis pour une autre application. | Réglez `audience` sur le `aud` du token ; avec Keycloak, ajoutez un mapper *Audience*. Voir [Keycloak](operations/authentication.md#keycloak). |
| `oauth2: cannot fetch the keys of an issuer` dans le log | Le serveur ne joint pas le fournisseur d'identité, ou le document de découverte nomme un autre émetteur. | Vérifiez l'URL depuis la machine du serveur, et que `issuer` correspond exactement au `issuer` du fournisseur. Ses tokens sont refusés tant qu'il ne répond pas ; le serveur réessaie chaque minute. |
| `WARN upload token generation skipped …` | `--disable-generate-token=false` alors qu'un token est configuré. Le token configuré reste utilisé. | Normal. Retirez le flag, ou retirez le token configuré pour en obtenir un généré. |
| `curl: (60) SSL certificate problem` | Certificat auto-signé ou autorité de certification privée. | `curl --cacert ca.pem` ; pour `localrectl`, `--server-ca-file ca.pem` ou `LOCAL_REGISTRY_CA_FILE=ca.pem`. |
| `400 Client sent an HTTP request to an HTTPS server.` | Du HTTP simple vers un serveur en TLS. | Utilisez `https://`. |
| L'interface web revient avec `login_error=expired` après la page de connexion | Le navigateur n'a pas gardé le cookie de la connexion : Safari refuse les cookies `Secure` sur `http://localhost`, ou la connexion a pris plus de 5 minutes. | Utilisez Chrome ou Firefox pour un test local, ou https ; reconnectez-vous. Consultez [OIDC](operations/authentication.md#oidc). |
| La déconnexion chez le fournisseur s'arrête sur une page d'erreur du fournisseur | L'adresse de retour de la déconnexion n'est pas enregistrée telle quelle chez le fournisseur (Keycloak : *Valid post logout redirect URIs*). | Enregistrez `logout-redirect-url`, telle que `local-registry config` l'affiche (`logout callback …`). Consultez [Se déconnecter chez le fournisseur](operations/authentication.md#se-déconnecter-chez-le-fournisseur). |
| La déconnexion chez le fournisseur répond `403` | La page de l'interface web a envoyé `Origin: null` (elle utilise `Referrer-Policy: no-referrer`), ou son origine n'est pas dans `cors.allowed-origins`. | Utilisez une autre politique de referrer sur la page qui envoie le formulaire de déconnexion, ou ajoutez son origine. |
| Connecté avec OIDC, mais seulement autorisé à lire | Le fournisseur n'a pas mis les rôles dans l'ID token. | Pour Keycloak, ajoutez un mapper *User Realm Role* avec *Add to ID token* ; vérifiez `roles` avec `/whoami`. Consultez [Connexion Keycloak](operations/authentication.md#connexion-keycloak). |

## Upload et publication

| Symptôme | Cause | Correction |
| --- | --- | --- |
| `422 registry.yaml not uploaded: every version needs its product card` | Pas de fiche produit en staging. | Ajoutez un `registry.yaml` (voir [Écrire registry.yaml](guides/write-registry-yaml.md)), ou passez `--product-file` à `localrectl`. Puis publiez de nouveau : le reste du staging est conservé. |
| `422 no artifact to publish: upload at least one file besides registry.yaml` | Le staging ne contient que des documents : `registry.yaml`, `metadata.json`, `CHANGELOG.md`, checksums. | Envoyez les fichiers que vous livrez. |
| `422 artifacts.json references <name>, which is not uploaded` | `artifacts.json` a été envoyé avant un fichier qu'il liste. | Envoyez ce fichier, puis de nouveau `artifacts.json`. |
| `422 <name> is uploaded but artifacts.json does not list it` | Un fichier en trop dans le staging : une tentative précédente, un binaire de build brut. | Supprimez le staging (`bin.local/.uploads/<product>/<version>`) et renvoyez. |
| `422 <name> is not listed in <checksums>` | Un fichier que le fichier de checksums ne couvre pas. | Ne l'envoyez pas, faites-le inclure par votre build, ou n'envoyez pas de fichier de checksums : la publication en écrit un. |
| `422 <name>: sha256 is … but … says …` | Le fichier a changé après le calcul de son checksum, ou le mauvais fichier a été envoyé. | Envoyez le bon fichier. |
| `422 metadata.json describes …, not …` | La version de l'URL n'est pas le tag de `metadata.json`. | Publiez sous le tag. Les scripts le lisent dans `metadata.json`. |
| `422 several checksums files: a and b` | Deux fichiers dont le nom finit par `checksums.txt`. | N'en gardez qu'un. |
| `409 version … is already published and cannot be changed` | Les versions publiées sont immuables. | Publiez un nouveau numéro de version. Consultez [Produits et versions](concepts/products-and-versions.md). |
| `400 version name release.json is reserved` (ou `index.json`, `artifacts.json`, `artifacts.goreleaser.json`) | Ces noms sont des fichiers du répertoire du produit. | Choisissez un autre nom de version. |
| `413 file exceeds … bytes` | Un fichier dépasse `max-upload-mb`. | Relevez `max-upload-mb`, ou envoyez le fichier en [envoi de gros fichier](guides/publish-large-files.md) : localrectl le fait de lui-même à partir de 100 Mio. Consultez [Quotas et staging](operations/quotas-and-staging.md). |
| `404 upload session not found` | Le gros envoi n'existe plus : il a été interrompu plus longtemps que `upload-session-ttl` (24 heures par défaut), terminé ou annulé. | Recommencez l'envoi. Avec localrectl, relancez la même commande. |
| `422 missing parts: …` | Des morceaux d'un gros fichier ne sont pas arrivés. | Avec localrectl, relancez la même commande. Sinon envoyez les morceaux manquants, puis terminez à nouveau. |
| `429 too many upload sessions in progress` | Trop de gros fichiers sont envoyés en même temps. | Attendez que certains se terminent, ou demandez à l'administrateur de relever `max-upload-sessions`. |
| `413 … would exceed its staging quota` / `422 … staged files (limit …)` | La version dépasse `max-version-mb`, ou a plus de fichiers que `max-version-files`. | Relevez le quota, ou retirez des fichiers du staging. |
| `507 upload staging area is full …` | Trop d'uploads non publiés, toutes versions confondues. | Publiez ou abandonnez les versions en attente, ou relevez `max-staging-mb`. |
| `507 not enough free disk space on the registry` | L'upload laisserait moins de `min-free-mb` libre. | Libérez de l'espace ou agrandissez le volume. |
| Upload coupé par un reverse proxy (`413` ou `504` venant du proxy) | Le proxy limite la taille du corps ou la durée. | Relevez la limite de taille et les délais du proxy. Consultez [Sécurité](operations/security.md). |
| Le fichier téléchargé commence par `--------------------------` | Le fichier a été envoyé avec `curl -F` (multipart). | Envoyez avec `curl -T fichier`. |

## localrectl

| Symptôme | Cause | Correction |
| --- | --- | --- |
| `already published` | La version est déjà publiée : une version ne change jamais. | Publiez une nouvelle version. Dans un job de CI qui peut s'exécuter deux fois, ajoutez `--if-exists skip`. |
| Le dossier à publier contient un sous-dossier | Le registre stocke des fichiers à plat. | Archivez le sous-dossier, par exemple `tar czf name.tar.gz -C dir name`, ou ajoutez `--compress-subdirs` (ou `--skip-subdirs`). Consultez [Publier des fichiers simples](guides/publish-plain-files.md). |
| `--product-file` ou `--version` manque | Les deux sont obligatoires, sauf `--version` pour un build GoReleaser dont le `metadata.json` donne la version. | Ajoutez l'option manquante. |
| Erreur TLS avec un registre au certificat privé | `localrectl` ne fait pas confiance à l'autorité de certification privée qui a signé le certificat. | Indiquez le certificat de l'autorité avec `--server-ca-file` ou `LOCAL_REGISTRY_CA_FILE`. |
| Code de sortie `2` | Mauvaise utilisation de la commande : option inconnue, argument manquant, réglage incorrect. | Vérifiez la commande avec `--help`, et les réglages utilisés avec `localrectl config`. |

## Lectures et téléchargements

| Symptôme | Cause | Correction |
| --- | --- | --- |
| `404` sur `/<product>/releases/latest` | Aucune version de ce produit n'a été publiée avec `latest=true`, ou `<product>/release.json` désigne une version non publiée. | Publiez avec `--latest`, ou voir [Changer la dernière version](guides/change-latest.md). |
| `404` sur `/<product>/artifacts` ou `/<product>/artifacts/<version>` | La version a été publiée sans `artifacts.json` (fichiers simples). | Lisez plutôt `/<product>/releases/<version>` : il existe pour chaque version. |
| `404` sur `/artifacts/metadatas/<product>` | Pas de dernière version, ou une version publiée sans `metadata.json`. | Lisez `/<product>/releases/<version>`. |
| `404` sur `POST /releases/v1.2.3` | Cette route dépréciée ne lit que le produit `gitlab`. | Utilisez `/releases/<product>/v1.2.3`. |
| `404` sur `/assets/binary/…` | Le chemin doit être relatif à l'asset path, chaque `/` encodé en `%2F`. Le staging, les fichiers cachés et les liens qui sortent de la version ne sont jamais servis. | Utilisez plutôt les URL données par `release.json`. |
| Valeurs `path` ou `url` relatives | `public-url` n'est pas réglé. | Réglez-le. Il s'applique aux versions publiées ensuite. Consultez [Configuration](operations/configuration.md). |
| Une version ou un produit manque dans `/products` ou `/<product>/index` | La version n'a pas de `release.json` : elle a été publiée avant le standard `local-registry/v1`. | Publiez-la de nouveau sous un nouveau numéro de version. |
| Un bucket est lent, ou un upload ou un téléchargement semble bloqué | Inconnue sans détails. | Démarrez le serveur avec `--debug` : chaque opération de stockage, les parties S3 et la progression de chaque transfert sont écrites sur la sortie d'erreur. Consultez [Supervision](operations/monitoring.md#sortie-de-debug). |
| Un téléchargement répond `302` avec un corps vide | `storage-downloads: redirect` : le fichier se télécharge depuis le bucket. | Suivez la redirection : `curl -L`. |
| L'URL signée répond `403` (`SignatureDoesNotMatch`, `Request has expired`) | L'horloge du serveur est fausse, l'URL a expiré, ou la session d'identifiants temporaires est terminée. | Synchronisez l'horloge (NTP) ; augmentez `storage-signed-url-ttl` ; redemandez le fichier au serveur. |
| L'URL signée est injoignable | Les clients joignent le bucket à une autre adresse que le serveur. | Définissez `storage-s3-public-endpoint`. |
| Téléchargement coupé | Aucune donnée n'a pu être envoyée pendant 20 secondes (client ou stockage bloqué). | Reprenez avec `curl -C -`. Consultez [Supervision](operations/monitoring.md). |
| `301` inattendu | `..` ou `//` dans l'URL. | Nettoyez l'URL. |

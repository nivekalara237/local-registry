---
title: Sécurité
description: Le modèle de sécurité de Local Registry, ce qui est public, le fonctionnement du token d'upload et des utilisateurs Basic, la protection des lectures, et le déploiement derrière HTTPS.
---

Cette page décrit ce que Local Registry protège, ce qu'il laisse ouvert volontairement, et comment le déployer sans risque. Lisez-la avant d'exposer le serveur au-delà de `localhost`.

## Le modèle en un tableau

| Action | Qui peut la faire | Protection |
| --- | --- | --- |
| Lire le catalogue, `release.json`, `index.json` | Quiconque atteint le serveur, par défaut | Aucune par défaut. Avec `--anonymous-read=false`, les mêmes identifiants que pour publier. Consultez [Protéger les lectures](#protéger-les-lectures). |
| Télécharger un fichier publié | Comme pour la lecture | L'intégrité vient des checksums sha256. Consultez [Intégrité](../concepts/integrity.md). |
| Envoyer des fichiers, publier une version | Les détenteurs du token d'upload, et les utilisateurs de `auth.type: basic` | `Authorization: Bearer <token>` ou `Authorization: Basic …`, comparés en temps constant. |
| Modifier ou supprimer une version publiée | Personne par l'API | Les versions publiées sont immuables (`409`). Seule une personne ayant accès au disque peut les modifier. |
| Lire le journal d'audit, la zone de staging | Personne par l'API | Jamais servis. |

> [!IMPORTANT]
> Par défaut, les lectures sont publiques. Si vos releases sont confidentielles, lancez le serveur avec `--anonymous-read=false`, et gardez-le sur un réseau privé.

## Méthodes d'authentification

La section `auth` du [fichier de configuration](configuration.md#fichier-de-configuration) choisit une méthode avec `auth.type` :

| `auth.type` | Qui publie | En-tête |
| --- | --- | --- |
| `token` (défaut) | Les détenteurs du token d'upload | `Authorization: Bearer <token>` |
| `basic` | Les utilisateurs configurés ; aussi le token d'upload s'il est défini (pratique pour la CI) | `Authorization: Basic base64(utilisateur:mot-de-passe)`, ou `Bearer <token>` |

Le serveur choisit la méthode selon le schéma de l'en-tête `Authorization`. Une réponse `401` porte un en-tête `WWW-Authenticate` par schéma accepté : le client sait quoi envoyer.

<Soon /> `jwt`, `oidc` et `ldap` sont prévus. Leurs sections sont acceptées dans le fichier mais pas lues, et `auth.type: jwt` (ou `oidc`, `ldap`) arrête le serveur avec `not implemented yet`.

## Le token d'upload

Il y a un token d'upload par serveur : un secret partagé que chaque éditeur présente.

- **D'où il vient** : `LOCAL_REGISTRY_UPLOAD_TOKEN`, sinon `auth.token.value` dans le fichier de configuration, sinon sa clé `upload-token`. Préférez `auth.token.value` : `upload-token` reste un raccourci mais pourra être déprécié. Les deux clés dans le même fichier arrêtent le serveur. Il n'y a pas de flag, car les flags apparaissent dans `ps`.
- **Sans token**, l'upload est désactivé : les routes d'upload répondent `403 upload is disabled: no token configured`, et le démarrage affiche `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled`. C'est le bon réglage pour un miroir en lecture seule.
- **Un token faux ou absent** reçoit `401 invalid or missing bearer token` avec `WWW-Authenticate: Bearer`. La tentative est écrite dans le [journal d'audit](audit-log.md) en `auth_failed`.
- **Le token n'est jamais affiché ni journalisé.** Les logs, le journal d'audit et `local-registry config` montrent son `token_id` à la place : les 12 premiers chiffres hexadécimaux de son sha256. Calculez-le vous-même pour rapprocher une ligne de log d'un token :

  ```sh
  printf %s "$LOCAL_REGISTRY_UPLOAD_TOKEN" | shasum -a 256 | cut -c1-12
  ```

  `release.json` enregistre le `token_id` qui a publié chaque version, dans `publishedBy`. Une version publiée par un utilisateur enregistre `basic:<nom d'utilisateur>` à la place.

### Créer et conserver le token

```sh
openssl rand -hex 32
```

Rangez-le dans un gestionnaire de secrets, puis transmettez-le au serveur et à ce qui publie (machines, pipelines CI) :

- systemd : dans le fichier de configuration, appartenant à l'utilisateur du service, mode `0600` ;
- Docker : `-e LOCAL_REGISTRY_UPLOAD_TOKEN` depuis l'environnement du shell ou de votre orchestrateur ;
- Kubernetes : un `Secret`, lu par `secretKeyRef` (voir [Installation](install.md)) ;
- CI : une variable secrète, masquée et protégée.

Les clients ne doivent jamais passer le token en argument de commande. [`localrectl`](../reference/localrectl.md) le lit dans `LOCAL_REGISTRY_UPLOAD_TOKEN` et ne l'affiche jamais. Avec curl, envoyez-le sur l'entrée standard :

```sh
printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" |
  curl -fsS -H @- -X POST "https://registry.corp.example/my-product/artifacts/v1.2.0/publish"
```

### Changer de token

Le serveur lit le token au démarrage.

1. Générez un nouveau token et rangez-le dans un gestionnaire de secrets.
2. Mettez à jour la configuration ou le secret du serveur, puis redémarrez-le. Les uploads en staging survivent au redémarrage.
3. Mettez à jour le token partout où vous publiez, par exemple dans les secrets de la CI. Les éditeurs qui utilisent encore l'ancien token reçoivent `401`.

Le nouveau `token_id` apparaît dans les logs à partir du redémarrage : vous distinguez les versions publiées avant et après le changement.

> [!WARNING]
> `--disable-generate-token=false` affiche un token généré sur la sortie standard. systemd, Docker, Kubernetes et la CI conservent souvent cette sortie. Utilisez un token fixe partout où les logs sont conservés.

## Utilisateurs (authentification Basic)

Avec `auth.type: basic`, chaque éditeur a un nom d'utilisateur et un mot de passe.

> [!WARNING]
> La configuration stocke chaque mot de passe **encodé en base64, pas hashé**. Quiconque peut lire le fichier peut décoder les mots de passe. Gardez le fichier de configuration et le fichier d'utilisateurs en mode `0600`, à l'utilisateur du service, et utilisez HTTPS : Basic envoie le mot de passe à chaque requête.

Encodez un mot de passe avec `printf` (`echo` ajoute un saut de ligne, qui change le résultat) :

```sh
printf '%s' 'le-mot-de-passe' | base64
```

Sous Windows : `[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('le-mot-de-passe'))`.

Déclarez les utilisateurs dans le fichier, dans un fichier d'utilisateurs à part, ou les deux :

```yaml
auth:
  type: basic
  basic:
    users:
      - username: alice
        password: ${ALICE_PASSWORD}   # la valeur base64, depuis l'environnement
        scopes: [read, publish]
    file: /etc/local-registry/users.csv
```

- `${VAR}` est remplacé par la valeur de la variable dans `password` et `file`. Une variable absente arrête le serveur.
- Le fichier d'utilisateurs est choisi selon son extension : `.csv` (`username,password,scopes`, une ligne d'en-tête facultative, les scopes entre guillemets : `alice,cGFzcw==,"read,publish"`), `.json` ou `.yaml` (une liste d'utilisateurs, avec les mêmes clés).
- Un nom d'utilisateur est unique et ne contient pas `:`. Un mot de passe qui n'est pas du base64 valide arrête le serveur.
- <Soon /> Les `scopes` sont enregistrés mais pas encore appliqués : chaque utilisateur peut publier et lire.
- `local-registry config` liste les noms d'utilisateurs, jamais un mot de passe.

Les clients envoient le mot de passe en clair, dans l'en-tête standard : `curl -u alice:le-mot-de-passe …`. Le serveur l'encode et le compare à la valeur stockée.

Le journal d'audit et `publishedBy` enregistrent un utilisateur sous la forme `basic:<nom d'utilisateur>`.

## Protéger les lectures

Par défaut, quiconque atteint le serveur peut lire et télécharger. Avec `--anonymous-read=false` (ou `LOCAL_REGISTRY_ANONYMOUS_READ=false`, ou `anonymous-read: false` dans le fichier), toutes les routes exigent les mêmes identifiants que la publication, sauf :

| Chemin | Pourquoi il reste public |
| --- | --- |
| `/healthz`, `/livez` | Les sondes de Docker, Kubernetes et des load balancers n'envoient pas d'identifiants. |
| `/capabilities` | Indique à un client comment envoyer et s'authentifier. |
| `/registry/json-schema` | Le schéma JSON du standard. |

- Tout appelant authentifié peut lire, quels que soient ses `scopes`.
- Une lecture refusée reçoit `401` et un événement `auth_failed` dans le [journal d'audit](audit-log.md).
- Le serveur refuse de démarrer avec `--anonymous-read=false` sans aucun identifiant (ni token, ni utilisateur).
- L'interface web demande des identifiants après un `401` et les envoie sur chaque requête. Avec les [sessions de connexion](#sessions-de-connexion), elle se connecte une fois et lit avec un cookie.

## Sessions de connexion

Avec `auth.session.enable: true`, un navigateur se connecte une fois sur `POST /auth/session`, puis lit avec un cookie au lieu d'envoyer `Authorization` à chaque requête. curl, localrectl et la CI continuent d'envoyer l'en-tête. Désactivé par défaut : sans cette option, rien ne change.

```yaml
auth:
  type: basic
  basic:
    file: /etc/local-registry/users.yaml
  session:
    enable: true
    idle-timeout: 1h        # termine une session inutilisée depuis cette durée
    absolute-timeout: 24h   # termine une session cette durée après la connexion, même active
    max-per-user: 10        # au-delà, une nouvelle connexion supprime la plus ancienne session
```

- **Le cookie lit, il n'écrit jamais.** Il authentifie seulement `GET`, `HEAD` et la déconnexion. L'upload et la publication exigent toujours l'en-tête `Authorization` : une page d'un autre site ne peut pas faire publier un navigateur.
- **Le cookie** : `__Host-lr_session`, `Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`, valable `absolute-timeout`. Un script de la page ne peut pas le lire. Chaque connexion reçoit un nouvel identifiant aléatoire (256 bits) ; le serveur n'en garde que le SHA-256.
- **En mémoire** : un redémarrage déconnecte tout le monde. Changer un mot de passe ou le jeton demande aussi un redémarrage, qui termine toutes les sessions.
- **HTTPS obligatoire** : une connexion en http simple est refusée (`400 sessions need https`), sauf sur `localhost` et les adresses de loopback. Derrière un reverse proxy TLS, le proxy doit envoyer `X-Forwarded-Proto: https`. Safari refuse les cookies `Secure` sur `http://localhost` : testez avec Chrome ou Firefox, ou en https.
- **Essais de mots de passe** : après 5 connexions échouées en une minute depuis une adresse pour un utilisateur, la connexion répond `429` avec `Retry-After`, pendant 1 minute, puis 2, 4… jusqu'à 15. Derrière un reverse proxy, tous les clients partagent son adresse.
- **Origines** : une connexion ou une déconnexion depuis une page d'une autre origine que `cors.allowed-origins` et celle du serveur est refusée avec `403`. Consultez [CORS](#cors).
- **Audit** : `session_login`, `session_login_failed`, `session_logout`, `session_expired`, avec le `subject` et le `user_agent` ; jamais le cookie. Consultez [Journal d'audit](audit-log.md).

Les routes sont décrites dans [Session de connexion](../reference/api/index.md#session-de-connexion).

## HTTPS

Sans TLS, tout circule en clair, token compris. Quand l'upload est activé sur une adresse autre que loopback sans TLS, le serveur démarre avec cet avertissement :

```
warning: upload is enabled on 0.0.0.0 without TLS: the token travels in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)
```

Vous avez deux options.

### Option 1 : TLS dans le serveur

```sh
local-registry serve --asset-path /srv/registry --address 0.0.0.0 --port 8443 \
  --tls-cert /etc/local-registry/fullchain.pem --tls-key /etc/local-registry/privkey.pem
```

- Le serveur ne parle que HTTPS, en TLS 1.2 ou plus. Une requête HTTP simple reçoit `400 Client sent an HTTP request to an HTTPS server.`
- Le certificat est chargé au démarrage. Une paire invalide arrête le serveur avec le code de sortie `1`. Redémarrez-le pour charger un certificat renouvelé.

### Option 2 : un reverse proxy TLS (recommandé)

Terminez TLS dans votre load balancer, votre contrôleur Ingress ou votre proxy, et gardez le registre sur une adresse privée. Configurez le proxy pour les uploads :

| Réglage du proxy | Valeur |
| --- | --- |
| Taille du corps de requête | Au moins `--max-upload-mb` (200 Mio par défaut). |
| Délais de lecture et d'envoi sur `/…/artifacts/…/files/…` et `/…/publish` | Jusqu'à 30 minutes, la limite d'upload du serveur. |
| Mise en mémoire tampon des requêtes | Désactivée pour les uploads si votre proxy le permet, pour que les gros fichiers passent en flux. |

Réglez ensuite `public-url` sur l'adresse qu'utilisent les clients (`https://registry.corp.example`), pour que les URL de téléchargement écrites par le registre pointent vers le proxy.

Le serveur journalise l'en-tête `X-Forwarded-For` qu'il reçoit, dans `forwarded_for`, sans lui faire confiance : le champ `remote` est toujours le pair TCP, ici votre proxy.

## CORS

Par défaut, une page web d'une autre origine ne peut pas lire l'API. Le serveur envoie les en-têtes CORS aux origines de `cors.allowed-origins` (fichier de configuration) ou, dans le build `-ui`, à sa propre interface web. Seules les lectures (`GET`, `HEAD`) sont autorisées, sans cookies, avec un en-tête `Authorization` quand les lectures sont protégées : les routes d'upload et de publication ne reçoivent jamais ces en-têtes, donc une page web ne peut pas publier, même si elle détient un token. `*` est refusé. Avec les [sessions de connexion](#sessions-de-connexion), ces origines peuvent aussi envoyer le cookie de session (`Access-Control-Allow-Credentials: true`) et se connecter ou se déconnecter sur `/auth/session`. Consultez [Interface web](./web-interface.md#cors).

## Ce qui est public sur le disque

Seules deux arborescences de l'asset path sont servies :

| Arborescence | Contenu | Servie |
| --- | --- | --- |
| `bin.local/assets/` | Versions publiées | Oui |
| `assets/` | Ancienne arborescence, lue par `POST /releases` | Oui |
| `bin.local/.uploads/` | Staging : envoyé, pas encore publié | Jamais |
| `bin.local/.uploads-tmp/` | Fichiers en cours de réception | Jamais |
| `bin.local/audit.log` | Journal d'audit, mode `0600` | Jamais |
| Tout le reste | | Jamais |

- Les fichiers et répertoires cachés (noms commençant par `.`) ne sont jamais servis.
- Les routes de téléchargement refusent un lien symbolique qui sort du répertoire de la version. Les routes du catalogue et d'upload suivent les liens trouvés sur le disque : ne mettez pas de liens dans l'asset path.
- Le serveur refuse de démarrer si `--audit-log` pointe dans une arborescence publique.

N'accordez l'écriture dans l'asset path qu'à l'utilisateur du service. Qui peut y écrire peut modifier les fichiers publiés.

## Liste de contrôle de durcissement

- [ ] Token d'upload de 32 octets aléatoires, dans un gestionnaire de secrets, jamais dans un dépôt.
- [ ] HTTPS, dans le serveur ou dans un reverse proxy ; `public-url` réglé sur l'adresse HTTPS.
- [ ] Le service tourne sous un utilisateur dédié et sans privilège (`registry`, uid `10001` dans l'image).
- [ ] L'asset path et le fichier de configuration appartiennent à cet utilisateur seul ; le fichier est en mode `0600`.
- [ ] Releases confidentielles : `--anonymous-read=false`, et accès en lecture restreint au niveau réseau.
- [ ] Avec `auth.type: basic` : les fichiers de configuration et d'utilisateurs sont en mode `0600`, et HTTPS est activé.
- [ ] Le journal d'audit est collecté et conservé. Consultez [Journal d'audit](audit-log.md).
- [ ] Les images conteneur sont épinglées sur une version exacte et leur signature est vérifiée. Consultez [Installation](install.md).
- [ ] Un serveur par asset path.
- [ ] Avec l'interface web, `ui.public-url` et `cors.allowed-origins` contiennent les adresses exactes utilisées : aucune autre origine ne peut lire l'API depuis un navigateur.

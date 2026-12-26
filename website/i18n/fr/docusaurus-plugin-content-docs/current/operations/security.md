---
title: Sécurité
description: Le modèle de sécurité de Local Registry, ce qui est public, la protection des lectures, les sessions de connexion, et le déploiement derrière HTTPS.
---

Cette page décrit ce que Local Registry protège, ce qu'il laisse ouvert volontairement, et comment le déployer sans risque. Lisez-la avant d'exposer le serveur au-delà de `localhost`. La façon dont les éditeurs prouvent qui ils sont (token, utilisateurs Basic, OAuth2, OIDC) a sa propre page : [Authentification](authentication.md).

## Le modèle en un tableau

| Action | Qui peut la faire | Protection |
| --- | --- | --- |
| Lire le catalogue, `release.json`, `index.json` | Quiconque atteint le serveur, par défaut | Aucune par défaut. Avec `--anonymous-read=false`, des identifiants qui portent la permission `read`. Consultez [Protéger les lectures](#protéger-les-lectures). |
| Télécharger un fichier publié | Comme pour la lecture | L'intégrité vient des checksums sha256. Consultez [Intégrité](../concepts/integrity.md). |
| Envoyer des fichiers, publier une version | Les appelants qui portent la permission `publish` : le token d'upload, les utilisateurs Basic, les tokens OAuth2, les navigateurs connectés | `Authorization: Bearer <token>` ou `Authorization: Basic …` ; depuis un navigateur, le cookie de session avec son jeton anti-CSRF. Consultez [Authentification](authentication.md) et [Écritures avec le cookie](#écritures-avec-le-cookie). |
| Modifier ou supprimer une version publiée | Personne par l'API | Les versions publiées sont immuables (`409`). Seule une personne ayant accès au disque peut les modifier. |
| Lire le journal d'audit, la zone de staging | Personne par l'API | Jamais servis. |

> [!IMPORTANT]
> Par défaut, les lectures sont publiques. Si vos releases sont confidentielles, lancez le serveur avec `--anonymous-read=false`, et gardez-le sur un réseau privé.

## Authentification

La section `auth` du [fichier de configuration](configuration.md#fichier-de-configuration) choisit comment les éditeurs prouvent qui ils sont, avec `auth.type` :

| `auth.type` | Qui publie | En-tête |
| --- | --- | --- |
| `token` (défaut) | Les détenteurs du token d'upload | `Authorization: Bearer <token>` |
| `basic` | Les utilisateurs configurés, et le token d'upload s'il est défini | `Authorization: Basic base64(utilisateur:mot-de-passe)`, ou `Bearer <token>` |
| `oauth2` (alias `jwt`) | Les détenteurs d'un token signé par un fournisseur d'identité ou une CI de confiance, et le token d'upload s'il est défini | `Authorization: Bearer <token>` |
| `oidc` | Comme `oauth2`, plus les personnes qui se connectent à l'interface web via le fournisseur : consultez [OIDC](authentication.md#oidc) | Comme `oauth2` ; le navigateur utilise son cookie de session |
| `ldap` <Soon /> | Pas encore implémenté : le serveur refuse de démarrer avec lui | — |

Chaque appelant reçoit ensuite des [permissions](authentication.md#permissions) (`read`, `publish`…) que les routes vérifient. Une réponse `401` porte un en-tête `WWW-Authenticate` par schéma accepté : le client sait quoi envoyer. Un `403 permission <nom> required` signifie que les identifiants sont valides mais n'ont pas le droit de faire cela.

Les secrets ne sont jamais affichés ni journalisés : le token d'upload apparaît sous son `token_id`, les utilisateurs en `basic:<nom>`, les appelants OAuth2 en `oauth2:<émetteur>:<sub>`. Chaque méthode, avec des exemples pour Keycloak, Casdoor, Dex, GitLab CI et GitHub Actions, est décrite dans [Authentification](authentication.md).

> [!WARNING]
> `--disable-generate-token=false` affiche un token généré sur la sortie standard. systemd, Docker, Kubernetes et la CI conservent souvent cette sortie. Utilisez un token fixe partout où les logs sont conservés.

## Protéger les lectures

Par défaut, quiconque atteint le serveur peut lire et télécharger. Avec `--anonymous-read=false` (ou `LOCAL_REGISTRY_ANONYMOUS_READ=false`, ou `anonymous-read: false` dans le fichier), toutes les routes exigent des identifiants qui portent la permission `read`, sauf :

| Chemin | Pourquoi il reste public |
| --- | --- |
| `/healthz`, `/livez` | Les sondes de Docker, Kubernetes et des load balancers n'envoient pas d'identifiants. |
| `/capabilities` | Indique à un client comment envoyer et s'authentifier. |
| `/registry/json-schema` | Le schéma JSON du standard. |
| `/auth/session`, `/auth/oidc/<name>/login`, `/auth/oidc/<name>/callback` | Les connexions : il faut pouvoir se connecter avant de lire. |

- Un appelant a besoin de la permission `read` : le token d'upload l'a, un utilisateur Basic sans `scopes` l'a, un token OAuth2 l'a sauf si le bloc `permissions` de l'émetteur l'omet. Consultez [Permissions](authentication.md#permissions).
- Les routes d'upload et de publication demandent seulement `publish`, et `/whoami` aucune permission : un pipeline autorisé à publier n'a pas besoin de lire.
- Des identifiants invalides reçoivent `401` et un événement `auth_failed` dans le [journal d'audit](audit-log.md) ; des identifiants valides sans `read` reçoivent `403` et un événement `permission_denied`.
- Le serveur refuse de démarrer avec `--anonymous-read=false` sans aucun identifiant (ni token, ni utilisateur, ni émetteur).
- L'interface web demande des identifiants après un `401` et les envoie sur chaque requête. Avec les [sessions de connexion](#sessions-de-connexion), elle se connecte une fois et lit avec un cookie.

## Sessions de connexion

Avec `auth.session.enable: true`, un navigateur se connecte une fois, puis utilise un cookie au lieu d'envoyer `Authorization` à chaque requête. Il se connecte sur `POST /auth/session` (avec un mot de passe Basic, le token d'upload ou un token OAuth2), ou auprès de son fournisseur d'identité quand `auth.type` vaut `oidc` (consultez [OIDC](authentication.md#oidc)). curl, localrectl et la CI continuent d'envoyer l'en-tête. Désactivé par défaut : sans cette option, rien ne change.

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

- **Le cookie lit, et écrit avec une seconde clé.** Il authentifie seul `GET` et `HEAD`. Une écriture (upload, publication) exige en plus le jeton anti-CSRF de la session. Consultez [Écritures avec le cookie](#écritures-avec-le-cookie).
- **Le cookie** : `__Host-lr_session`, `Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`, valable `absolute-timeout`. Un script de la page ne peut pas le lire. Chaque connexion reçoit un nouvel identifiant aléatoire (256 bits) ; le serveur n'en garde que le SHA-256.
- **En mémoire** : un redémarrage déconnecte tout le monde. Changer un mot de passe ou le jeton demande aussi un redémarrage, qui termine toutes les sessions.
- **Tokens OAuth2** : une session ouverte avec un token s'arrête quand le token expire, si cela arrive avant `absolute-timeout`. La session garde les permissions qu'avait le token à la connexion.
- **Connexions OIDC** : la session suit `idle-timeout` et `absolute-timeout`, pas l'expiration de l'ID token, et garde les rôles lus à la connexion. `DELETE /auth/session` termine la session du registry, pas celle chez le fournisseur ; la [déconnexion chez le fournisseur](authentication.md#se-déconnecter-chez-le-fournisseur) termine les deux.
- **L'ID token reste sur le serveur.** La session d'une connexion OIDC garde son ID token en mémoire, seulement pour la déconnexion chez le fournisseur. Il ne va jamais aux scripts du navigateur, dans les logs, le journal d'audit ni une URL : la déconnexion le poste au fournisseur depuis une page dont la `Content-Security-Policy` n'exécute que son propre script (par son empreinte), ne laisse partir son formulaire que vers le fournisseur, le retour de la déconnexion et l'interface web, et interdit l'affichage dans un cadre. Comme le registry accepte ces ID tokens comme jetons Bearer jusqu'à leur expiration, une URL qui en contiendrait un serait un identifiant dans l'historique du navigateur et dans les logs du fournisseur.
- **Déconnexion chez le fournisseur** : elle demande le `csrfToken` de la session dans le formulaire, et une `Origin` autorisée, comme une écriture. Une page d'un autre site ne peut déconnecter personne en silence : sans session, le fournisseur demande une confirmation.
- **HTTPS obligatoire** : une connexion en http simple est refusée (`400 sessions need https`), sauf sur `localhost` et les adresses de loopback. Derrière un reverse proxy TLS, le proxy doit envoyer `X-Forwarded-Proto: https`. Safari refuse les cookies `Secure` sur `http://localhost` : testez avec Chrome ou Firefox, ou en https.
- **Essais de mots de passe** : après 5 connexions échouées en une minute depuis une adresse pour un utilisateur, la connexion répond `429` avec `Retry-After`, pendant 1 minute, puis 2, 4… jusqu'à 15. Derrière un reverse proxy, tous les clients partagent son adresse.
- **Origines** : une connexion ou une déconnexion depuis une page d'une autre origine que `cors.allowed-origins` et celle du serveur est refusée avec `403`. Consultez [CORS](#cors).
- **Audit** : `session_login`, `session_login_failed`, `session_logout` (avec `provider_logout: true` pour la déconnexion chez le fournisseur), `session_expired`, `csrf_refused`, avec le `subject` et le `user_agent` ; jamais le cookie ni un jeton. Consultez [Journal d'audit](audit-log.md).

Les routes sont décrites dans [Session de connexion](../reference/api/index.md#session-de-connexion) et [Connexion OIDC](../reference/api/index.md#connexion-oidc).

### Écritures avec le cookie

Un navigateur connecté peut envoyer et publier avec son cookie, si ses permissions le permettent, quelle que soit sa façon de se connecter. Un cookie part tout seul : une page d'un autre site pourrait donc essayer de faire écrire le navigateur (*cross-site request forgery*, CSRF). Trois verrous l'en empêchent :

1. **Un jeton anti-CSRF** par session : 256 bits aléatoires, donnés dans `csrfToken` par la connexion et par `GET /whoami` avec le cookie, jamais dans un cookie. Chaque écriture avec le cookie l'envoie dans l'en-tête `X-CSRF-Token`. Sans lui, ou avec un autre : `403` et un événement `csrf_refused`. Une page d'un autre site ne peut pas le lire.
2. **`SameSite=Strict`** : le navigateur n'envoie pas le cookie avec une requête lancée par un autre site.
3. **L'origine** : une écriture qui envoie le cookie depuis une page d'une autre origine que `cors.allowed-origins` et celle du serveur est refusée avec `403`.

Une requête avec un en-tête `Authorization` est vérifiée comme avant : ni le cookie ni le jeton ne sont nécessaires. curl, localrectl et la CI ne changent rien.

### Le cookie d'une connexion par redirection

Une [connexion par redirection](authentication.md#oidc) pose un second cookie, `__Host-lr_oidc`, le temps de la connexion seulement : `Secure`, `HttpOnly`, `SameSite=Lax` (le fournisseur renvoie le navigateur depuis un autre site), `Max-Age=300`. Il contient le `state` de la connexion, et le callback vérifie que le navigateur qui revient est celui qui est parti : un lien d'un attaquant, avec sa propre connexion, est refusé (*login CSRF*). Le callback l'efface. Le registry envoie aussi au fournisseur un challenge PKCE (`S256`) et un `nonce`, pour qu'un code ou un ID token volé en route ne serve à rien.

## HTTPS

Sans TLS, tout circule en clair, token compris. Quand l'upload est activé sur une adresse autre que loopback sans TLS, le serveur démarre avec cet avertissement :

```
warning: upload is enabled on 0.0.0.0 without TLS: the token or the passwords travel in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)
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

Par défaut, une page web d'une autre origine ne peut pas lire l'API. Le serveur envoie les en-têtes CORS aux origines de `cors.allowed-origins` (fichier de configuration) ou, dans le build `-ui`, à sa propre interface web. Sans sessions de connexion, seules les lectures (`GET`, `HEAD`) sont autorisées, sans cookies, avec un en-tête `Authorization` quand les lectures sont protégées : les routes d'upload et de publication ne reçoivent jamais ces en-têtes, donc une page web ne peut pas publier, même si elle détient un token. `*` est refusé. Avec les [sessions de connexion](#sessions-de-connexion), ces origines peuvent aussi envoyer le cookie de session (`Access-Control-Allow-Credentials: true`), se connecter ou se déconnecter sur `/auth/session` et `POST /auth/oidc/<name>/login`, et écrire avec le cookie et son `X-CSRF-Token` (`POST`, `PUT`, `DELETE`), jamais avec un en-tête `Authorization`. Consultez [Interface web](./web-interface.md#cors).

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
- [ ] Chaque éditeur n'a que les permissions dont il a besoin : `publish` pour les pipelines, `read` pour les lecteurs. Consultez [Permissions](authentication.md#permissions).
- [ ] Avec `auth.type: oauth2` : chaque émetteur a une `audience`, et un émetteur CI qui accorde `any-token` est encadré par `required-claims`.
- [ ] Avec `auth.type: oidc` : le secret du client vient de l'environnement (`${…}`), le callback est enregistré exactement chez le fournisseur, et `self-login` reste désactivé sauf besoin.
- [ ] Le journal d'audit est collecté et conservé. Consultez [Journal d'audit](audit-log.md).
- [ ] Les images conteneur sont épinglées sur une version exacte et leur signature est vérifiée. Consultez [Installation](install.md).
- [ ] Un serveur par asset path.
- [ ] Avec l'interface web, `ui.public-url` et `cors.allowed-origins` contiennent les adresses exactes utilisées : aucune autre origine ne peut lire l'API depuis un navigateur.

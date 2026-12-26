---
title: Authentification
description: Qui peut publier et lire sur votre registry. Le token d'upload, les utilisateurs Basic, les tokens OAuth2 de Keycloak, Casdoor, Dex, GitLab CI ou GitHub Actions, et la connexion OIDC de l'interface web, avec des configurations prêtes à l'emploi.
---

Un registry est l'endroit où l'on vient chercher du logiciel, et c'est précisément ce qui en fait une cible. Cette page explique, sans jargon, comment Local Registry décide **qui vous êtes** et **ce que vous avez le droit de faire**, puis détaille chaque méthode avec une configuration à copier.

## Pourquoi c'est important

Imaginez le registry comme une vitrine. Tout le monde en aval fait confiance à ce qu'il y trouve : on télécharge un binaire, on l'exécute, parfois on l'envoie en production. Trois choses peuvent mal tourner :

- **Quelqu'un publie ce qu'il ne devrait pas.** Un secret volé, et un attaquant glisse une version piégée dans la vitrine. C'est le scénario qui fait peur : il touche tous les utilisateurs de votre logiciel. On parle d'*attaque de la chaîne d'approvisionnement*.
- **Quelqu'un lit ce qu'il ne devrait pas.** Si vos releases sont internes, une fuite expose du code, des noms de clients, ou simplement des choses qui n'avaient pas vocation à être publiques.
- **Personne ne sait qui a fait quoi.** Sans un nom sur chaque publication, un incident tourne aux devinettes.

Local Registry y répond avec trois idées :

1. **L'authentification** : chaque requête qui modifie quelque chose porte des identifiants : un token, un mot de passe, ou un token signé par votre fournisseur d'identité.
2. **Les permissions** : une fois qu'il sait qui vous êtes, le serveur vérifie que vous avez le droit de faire *ceci* : lire, publier…
3. **Les traces** : chaque publication enregistre son auteur (`publishedBy` dans `release.json`), et le [journal d'audit](audit-log.md) garde chaque tentative, y compris les refusées.

Deux filets de sécurité complètent le tableau : une version publiée ne peut jamais être modifiée par l'API, et chaque fichier porte un checksum sha256 que les clients vérifient (consultez [Intégrité](../concepts/integrity.md)).

> [!TIP]
> Quelle que soit la méthode choisie, placez le serveur derrière **HTTPS**. Des identifiants envoyés en http simple peuvent être lus par n'importe qui sur le chemin. Consultez [HTTPS](security.md#https).

## Les méthodes en bref

La méthode se choisit avec `auth.type` dans le [fichier de configuration](configuration.md#fichier-de-configuration).

- **Token** (`auth.type: token`, le défaut) : un seul secret partagé, le *token d'upload*, que chaque éditeur présente.
  *Pourquoi :* le plus simple qui fonctionne. Parfait pour un seul pipeline CI, un labo à la maison, ou pour démarrer en cinq minutes.
- **Basic** (`auth.type: basic`) : chaque personne a un nom d'utilisateur et un mot de passe, listés dans la configuration ou dans un fichier d'utilisateurs.
  *Pourquoi :* vous voulez savoir *qui* a publié, et donner à chacun ses propres droits, sans faire tourner de serveur d'identité.
- **OAuth2** (`auth.type: oauth2`) : les éditeurs envoient un token signé par un fournisseur d'identité que vous utilisez déjà (Keycloak, Casdoor, Dex…) ou par votre CI (GitLab, GitHub Actions). Le registry vérifie la signature, il ne voit jamais de mot de passe.
  *Pourquoi :* personnes et machines gardent un seul compte, géré à un seul endroit : on quitte l'entreprise, on perd l'accès partout. Les pipelines CI reçoivent des tokens de courte durée au lieu d'un secret qui vit des années.
- **OIDC** (`auth.type: oidc`) : OAuth2, plus une connexion pour les personnes dans l'interface web. Elles sont envoyées vers la page de connexion de votre fournisseur d'identité, comme avec les boutons « Se connecter avec… », et reviennent connectées.
  *Pourquoi :* l'option la plus confortable pour un humain dans un navigateur : authentification unique, double authentification, aucun mot de passe ni token manipulé par le registry.

Le token d'upload continue de fonctionner à côté de Basic et d'OAuth2 lorsqu'il est défini : pratique pour un vieux pipeline, ou comme clé de secours.

## Pas à pas : se connecter et se déconnecter

Cette section suit une personne, ou un pipeline, de la première requête jusqu'à la déconnexion, méthode par méthode, de la plus simple à la plus complète. Le détail de chaque réglage vient plus bas dans la page.

### 1. Un outil avec un token ou un mot de passe (Token, Basic)

Un outil comme `curl`, un script ou un job de CI n'a pas besoin de « se connecter » : **chaque requête porte les identifiants**, et le registry les vérifie à chaque fois.

```mermaid
sequenceDiagram
    participant C as Outil (curl, CI, script)
    participant R as Local Registry
    C->>R: PUT …/files/app.tar.gz avec Authorization: Bearer <token> ou Basic <user:password>
    R->>R: qui est-ce ? a-t-il le droit de publier ?
    R-->>C: 201 Created (ou 401 identifiants faux, 403 permission manquante)
```

Il n'y a pas de déconnexion : il suffit de ne plus envoyer les identifiants. Pour retirer un accès, changez le token ou supprimez l'utilisateur, puis redémarrez le serveur.

### 2. Un outil avec un token de votre fournisseur (OAuth2)

Même principe, mais le token vient de votre fournisseur d'identité ou de votre CI, et expire au bout de quelques minutes. L'outil demande un token neuf au fournisseur, puis l'envoie à chaque requête ; le registry vérifie la signature localement. Consultez le schéma dans [OAuth2](#oauth2).

### 3. Une personne dans l'interface web : la session de connexion

Un navigateur n'envoie pas un mot de passe à chaque clic. Il **se connecte une fois** et reçoit un cookie, la *session de connexion* (`auth.session.enable: true`) :

```mermaid
sequenceDiagram
    participant B as Navigateur (interface web)
    participant R as Local Registry
    B->>R: POST /auth/session avec Basic ou Bearer, une seule fois
    R-->>B: 200 : qui vous êtes, un csrfToken, et le cookie de session
    B->>R: GET /products (le cookie seul)
    R-->>B: 200
    B->>R: PUT …/files/app.tar.gz (le cookie + X-CSRF-Token)
    R-->>B: 201
    B->>R: DELETE /auth/session (déconnexion)
    R-->>B: 204, cookie effacé
```

- Le cookie seul suffit pour **lire**. Pour **écrire**, la page envoie aussi le `csrfToken` reçu à la connexion : une page d'un autre site peut faire envoyer le cookie par le navigateur, mais ne peut pas lire ce jeton.
- La session se termine à la déconnexion, après `idle-timeout` sans utilisation (1 heure), après `absolute-timeout` (24 heures), ou au redémarrage du serveur.

Consultez [Sessions de connexion](security.md#sessions-de-connexion).

### 4. Une personne avec la page de connexion de votre fournisseur (OIDC)

Avec OIDC, la personne se connecte **chez le fournisseur** (Keycloak, Casdoor, Dex…), et le registry ouvre la même session de connexion que ci-dessus. Il y a deux façons d'entrer :

- **Redirection** (recommandée) : le navigateur va sur la page de connexion du fournisseur, puis revient. Le registry ne voit jamais le mot de passe. Consultez le schéma dans [OIDC](#oidc).
- **Self-login** : l'interface web affiche son propre formulaire, et le registry vérifie le mot de passe auprès du fournisseur :

```mermaid
sequenceDiagram
    participant B as Navigateur (interface web)
    participant R as Local Registry
    participant P as Fournisseur d'identité
    B->>R: POST /auth/oidc/corp/login {"username", "password"}
    R->>P: les vérifier (password grant, secret du client)
    P-->>R: ID token
    R->>R: vérifier l'ID token, lire les rôles, garder l'ID token dans la session
    R-->>B: 200 : qui vous êtes, un csrfToken, et le cookie de session
```

Dans les deux cas, les rôles sont lus **une fois**, à la connexion, et la session suit ensuite `auth.session`, pas l'expiration de l'ID token : être encore connecté une heure plus tard est normal.

### 5. Se déconnecter

L'interface web a un seul bouton **Se déconnecter**. Ce qu'il fait dépend de la session :

| Session | Ce que fait le bouton |
| --- | --- |
| Token, Basic, ou un fournisseur OIDC sans déconnexion (Dex) | Déconnecte du registry seulement (`DELETE /auth/session`). |
| OIDC, avec un fournisseur qui propose la déconnexion (Keycloak, Casdoor) | Déconnecte du registry **et** du fournisseur. |

La déconnexion du registry seul :

```mermaid
sequenceDiagram
    participant B as Navigateur (interface web)
    participant R as Local Registry
    B->>R: DELETE /auth/session
    R-->>B: 204, cookie effacé
    Note over B: toujours connecté chez le fournisseur : la connexion par redirection suivante peut ne pas redemander le mot de passe
```

La déconnexion chez le fournisseur aussi :

```mermaid
sequenceDiagram
    participant B as Navigateur (interface web)
    participant R as Local Registry
    participant P as Fournisseur d'identité
    B->>R: POST /auth/oidc/corp/logout (formulaire : csrf_token, return_to)
    R->>R: vérifier l'origine et le csrfToken, fermer la session
    R-->>B: 200 : une page qui poste aussitôt l'ID token au fournisseur
    B->>P: POST end_session_endpoint (id_token_hint, client_id, state…)
    P->>P: fermer la session chez le fournisseur
    P-->>B: 302 vers /auth/oidc/corp/logout/callback?state=…
    B->>R: GET /auth/oidc/corp/logout/callback?state=…
    R-->>B: 303 vers l'interface web avec ?logout=done
```

En cas de problème (un `csrfToken` faux, un fournisseur injoignable), le navigateur revient avec `?logout_error=failed` et la session reste ouverte : l'interface web propose alors la déconnexion du registry seul. Consultez [Se déconnecter chez le fournisseur](#se-déconnecter-chez-le-fournisseur) pour la configuration.

## Permissions

Savoir *qui* vous êtes ne fait que la moitié du travail. Le serveur vérifie ensuite *ce que* vous pouvez faire, avec quatre permissions :

| Permission | Ce qu'elle autorise |
| --- | --- |
| `read` | Lire le catalogue et télécharger les fichiers, quand les lectures sont protégées (`--anonymous-read=false`). |
| `publish` | Envoyer des fichiers et publier une version (y compris les [envois de gros fichiers](../guides/publish-large-files.md)). |
| `delete` | Réservée à la suppression de versions. Aucune route ne l'utilise encore. |
| `update-product` | Réservée aux modifications d'un produit. Aucune route ne l'utilise encore. |

Qui reçoit quoi :

| Méthode | Permissions |
| --- | --- |
| Token d'upload | Toutes : c'est la clé de l'administrateur. |
| Utilisateur Basic | Celles listées dans ses `scopes` ; **`read` seulement** s'il n'en a aucun. |
| Token OAuth2, connexion OIDC | Celles qu'accorde le bloc `permissions` de l'émetteur ; **`read` seulement** sans ce bloc. Une connexion OIDC les lit dans l'ID token. |

Quelques règles qui évitent les surprises :

- **Les lectures sont publiques par défaut.** `read` ne compte qu'avec `--anonymous-read=false`. Consultez [Protéger les lectures](security.md#protéger-les-lectures).
- **Écrire ne demande pas `read`.** Un pipeline CI qui n'a que `publish` peut envoyer et publier, sans pouvoir parcourir le registry.
- **`/whoami` ne demande aucune permission** : tout identifiant valide peut demander qui il est.
- **Une faute de frappe arrête le serveur.** `scopes: [read, pubish]` ne retire pas un droit en silence : le serveur refuse de démarrer et nomme le coupable.
- Un appelant sans la permission reçoit `403 permission publish required`, et le [journal d'audit](audit-log.md) enregistre un événement `permission_denied` avec qui a essayé et ce qui manquait.

Pour savoir ce que vaut un identifiant, demandez au serveur :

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

Dans cette réponse, `scopes` liste les permissions accordées, quelle que soit la méthode.

## Token

Le token d'upload est un secret unique partagé par tous les éditeurs. Le serveur le compare en temps constant et ne l'affiche jamais.

### Mettre en place le token

1. Générez une longue valeur aléatoire :

   ```sh
   openssl rand -hex 32
   ```

2. Donnez-la au serveur, par l'environnement (il l'emporte sur le fichier) :

   ```sh
   export LOCAL_REGISTRY_UPLOAD_TOKEN='collez-la-valeur-ici'
   local-registry serve --asset-path /srv/registry
   ```

   ou dans le fichier de configuration, gardé en mode `0600` :

   ```yaml
   auth:
     type: token          # le défaut, vous pouvez l'omettre
     token:
       value: collez-la-valeur-ici
   ```

   L'ancienne clé `upload-token` fonctionne encore mais pourra être dépréciée ; les deux dans le même fichier arrêtent le serveur. Il n'y a volontairement pas d'option en ligne de commande : les options apparaissent dans `ps`.

3. Transmettez la même valeur à ce qui publie : une variable CI masquée, un `Secret` Kubernetes, un gestionnaire de secrets.

Sans aucun token (et sans utilisateurs), le registry est en lecture seule : les routes d'upload répondent `403 upload is disabled: no token configured`. C'est exactement ce qu'il faut pour un miroir.

### Utiliser le token

```sh
# Avec le script fourni : il envoie LOCAL_REGISTRY_UPLOAD_TOKEN sur stdin, jamais en ligne de commande
LOCAL_REGISTRY_URL=https://registry.corp.example scripts/upload.sh my-product dist/artifacts.json

# Avec curl : envoyez l'en-tête sur l'entrée standard
printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" |
  curl -fsS -H @- https://registry.corp.example/whoami
```

[`localrectl`](../reference/localrectl.md) le lit aussi dans `LOCAL_REGISTRY_UPLOAD_TOKEN`.

### Le reconnaître dans les logs

Les logs, le journal d'audit, `local-registry config` et `publishedBy` montrent une empreinte au lieu du token : son `token_id`, les 12 premiers chiffres hexadécimaux de son sha256.

```sh
printf %s "$LOCAL_REGISTRY_UPLOAD_TOKEN" | shasum -a 256 | cut -c1-12
```

### Le renouveler

Le serveur lit le token au démarrage. Générez-en un nouveau, mettez à jour la configuration du serveur et redémarrez-le (les envois en staging survivent), puis mettez à jour vos pipelines. L'ancien token reçoit désormais `401`, et le nouveau `token_id` distingue les publications d'avant et d'après.

> [!WARNING]
> Un seul token pour tout le monde, c'est une seule fuite qui expose tout le monde, et des logs incapables de distinguer deux éditeurs. Dès que plusieurs personnes ou pipelines publient, passez à Basic ou OAuth2, et gardez le token pour les urgences.

## Authentification Basic

Chaque éditeur reçoit un nom d'utilisateur, un mot de passe et une liste de permissions. Les clients les envoient dans l'en-tête standard `Authorization: Basic`, que tous les outils comprennent (`curl -u`, navigateurs, bibliothèques HTTP).

### Mettre en place les utilisateurs

1. Encodez chaque mot de passe en base64. Utilisez `printf`, pas `echo`, qui ajoute un retour à la ligne et change le résultat :

   ```sh
   printf '%s' 'le-mot-de-passe' | base64
   ```

   Sous Windows : `[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('le-mot-de-passe'))`.

2. Déclarez les utilisateurs dans le fichier de configuration, dans un fichier séparé, ou les deux :

   ```yaml
   auth:
     type: basic
     token:
       value: ${LOCAL_REGISTRY_UPLOAD_TOKEN}   # optionnel : le token continue de fonctionner à côté
     basic:
       users:
         - username: alice
           password: ${ALICE_PASSWORD}         # la valeur base64, lue dans l'environnement
           scopes: [read, publish]
         - username: bob                       # sans scopes : lecture seule
           password: Ym9iLXNlY3JldA==
       file: /etc/local-registry/users.csv
   ```

   Le fichier d'utilisateurs est choisi selon son extension :

   - `.csv` : `username,password,scopes`, une ligne d'en-tête optionnelle, les scopes entre guillemets :

     ```csv
     username,password,scopes
     carol,Y2Fyb2wtcHc=,"read,publish"
     ci-nightly,bmlnaHRseQ==,publish
     ```

   - `.json` ou `.yaml` : une liste d'utilisateurs avec les mêmes clés que ci-dessus.

3. Démarrez le serveur. `local-registry config` liste les noms d'utilisateurs (jamais un mot de passe) pour vérifier ce qui a été chargé.

Bon à savoir :

- `scopes` peut aussi s'appeler `permissions` (renseignez l'un des deux). C'est une liste ou une chaîne séparée par des virgules : `scopes: read, publish`.
- `${VAR}` est remplacé dans `password` et `file`. Une variable non définie arrête le serveur : un secret manquant ne devient jamais un mot de passe vide.
- Un nom d'utilisateur est unique et ne contient pas de `:`. Un mot de passe qui n'est pas du base64 valide arrête le serveur.
- Le journal d'audit et `publishedBy` nomment l'utilisateur `basic:<nom d'utilisateur>`.

> [!WARNING]
> Les mots de passe sont stockés **encodés, pas hachés** : quiconque lit le fichier peut les décoder. Gardez le fichier de configuration et le fichier d'utilisateurs en mode `0600`, appartenant à l'utilisateur du service, et utilisez toujours HTTPS : Basic envoie le mot de passe à chaque requête.

### Utiliser un compte Basic

```sh
curl -u alice:le-mot-de-passe https://registry.corp.example/whoami

LOCAL_REGISTRY_URL=https://registry.corp.example \
  scripts/upload.sh --basic "alice:$ALICE_PLAIN_PASSWORD" my-product dist/artifacts.json
```

Les clients envoient le mot de passe en clair ; le serveur l'encode et compare. Un mauvais mot de passe reçoit `401 invalid or missing credentials: send Basic or Bearer`, et le navigateur de l'interface web peut se connecter une fois avec une [session de connexion](security.md#sessions-de-connexion).

Pour changer un mot de passe ou retirer un utilisateur, modifiez le fichier et redémarrez le serveur.

## OAuth2

Avec OAuth2, le registry ne gère plus aucun compte : votre fournisseur d'identité s'en charge. Les éditeurs obtiennent de lui un **token signé** (un JWT) et l'envoient en `Authorization: Bearer <token>`. Le registry ne vérifie que trois choses : la signature est authentique, le token a été émis pour lui, et il n'a pas expiré. Ensuite, il lit qui est l'appelant et quels rôles il possède.

```mermaid
sequenceDiagram
    participant C as Éditeur (personne ou CI)
    participant P as Fournisseur d'identité
    participant R as Local Registry
    R->>P: au démarrage, puis toutes les heures : récupère les clés publiques
    C->>P: se connecte (mot de passe, secret client, identité CI…)
    P-->>C: token signé, valable quelques minutes
    C->>R: PUT …/files/app.tar.gz, Authorization: Bearer <token>
    R->>R: vérifie signature, émetteur, audience, expiration, puis permissions
    R-->>C: 201 Created
```

Rien n'est envoyé au fournisseur à chaque requête : la vérification est locale, avec des clés gardées en mémoire. Le registry contacte le fournisseur au démarrage, puis une fois par heure pour suivre les rotations de clés, et au plus une fois par minute quand un token nomme une clé qu'il ne connaît pas encore.

### Mettre en place OAuth2

La configuration liste les **émetteurs** (*issuers*) de confiance, un bloc chacun :

```yaml
auth:
  type: oauth2
  token:
    value: ${LOCAL_REGISTRY_UPLOAD_TOKEN}   # optionnel : le token d'upload continue de fonctionner
  oauth2:
    issuers:
      - name: corp                           # nom court : apparaît dans les logs et dans publishedBy
        issuer: https://sso.corp.example/realms/main
        audience: [local-registry]           # le token doit avoir été émis pour nous
        claims:
          name: preferred_username
          email: email
          roles: realm_access.roles
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
```

C'est suffisant pour la plupart des fournisseurs : les clés sont trouvées automatiquement grâce au document de découverte du fournisseur (`<issuer>/.well-known/openid-configuration`).

#### Les clés d'un émetteur

| Clé | Obligatoire | Signification |
| --- | --- | --- |
| `name` | oui | Un nom court : minuscules, chiffres et `-`. L'appelant devient `oauth2:<name>:<sub>`. |
| `issuer` | oui | Comparé **exactement** au claim `iss` du token, slash final compris. Copiez-le depuis le document de découverte du fournisseur. |
| `audience` | oui | Une ou plusieurs valeurs ; le `aud` du token doit en contenir une. Empêche un token émis pour une autre application d'être accepté ici. |
| `jwks-url` | non | L'adresse des clés publiques, quand la découverte n'est pas disponible. |
| `public-key-file` | non | Un fichier PEM de clés publiques, pour un fournisseur que le registry ne peut pas joindre. Lu une fois au démarrage ; `${VAR}` est remplacé. |
| `algorithms` | non | Les algorithmes de signature acceptés. Défaut : `RS256, RS384, RS512, PS256, ES256, ES384, EdDSA`. |
| `claims` | non | Où lire les informations de l'appelant dans le token. Consultez [Lire le token](#lire-le-token). |
| `permissions` | non | Quels tokens reçoivent quelle permission. Sans lui : `read` seulement. Consultez [Accorder les permissions](#accorder-les-permissions). |
| `required-claims` | non | Des claims qui doivent avoir une valeur donnée, comme `namespace_path: platform`. Sinon le token est refusé. |

Et trois réglages globaux, rarement utiles :

| Clé | Défaut | Signification |
| --- | --- | --- |
| `auth.oauth2.clock-skew` | `60s` | Tolérance sur les dates du token, pour les horloges qui dérivent. |
| `auth.oauth2.jwks-refresh` | `1h` | Fréquence à laquelle les clés sont récupérées à nouveau. |
| `auth.oauth2.token.max-size` | `16384` | Un token plus long est refusé sans être lu. |

`auth.type: jwt` est accepté comme autre nom de `oauth2`.

#### Lire le token

Un token est un petit document JSON. `claims` indique au registry où regarder, avec un chemin :

| Clé | Défaut | Exemple de chemin |
| --- | --- | --- |
| `subject` | `sub` | L'identifiant stable de l'appelant. Obligatoire dans le token. |
| `name` | le subject | `preferred_username`, `name`, `project_path` |
| `email` | — | `email` |
| `roles` | — | `realm_access.roles`, `groups`, `roles.name` |
| `permissions` | — | `scope`, `scp`, `permissions.name` |

Comment fonctionnent les chemins :

- Un point descend d'un niveau : `realm_access.roles` lit `{"realm_access": {"roles": [...]}}`.
- **À travers une liste, le chemin s'applique à chaque élément.** `roles.name` sur `{"roles": [{"name": "admin"}, {"name": "dev"}]}` donne `admin` et `dev`. C'est ainsi que Casdoor écrit ses rôles.
- Un nom qui contient un point s'écrit entre crochets : `["https://corp.example/groups"]`.
- Pour `roles` et `permissions` : une liste garde ses valeurs ; une chaîne seule est découpée sur les espaces (`"openid lr-publish"` donne deux valeurs, la forme habituelle de `scope`) ; un objet donne ses clés. Une valeur rencontrée deux fois compte une fois.
- Pour `subject`, `name` et `email`, le chemin doit mener à exactement une valeur. Deux valeurs pour le subject font refuser le token, pour rester sans ambiguïté.
- Un chemin absent n'est pas une erreur : l'appelant n'a simplement pas de rôles, et reçoit les permissions ouvertes à tout token.

#### Accorder les permissions

Chaque permission liste qui la reçoit. Une seule correspondance suffit :

```yaml
permissions:
  read:
    any-token: true                 # tout token valide de cet émetteur
  publish:
    roles: [lr-publishers]          # un rôle ou un groupe du token…
    permissions: [lr-publish]       # …ou l'une de ses permissions / scopes
  delete:
    roles: lr-admins                # une valeur seule fonctionne aussi
```

- `any-token: true` fonctionne sur n'importe quelle permission. `publish: {any-token: true}` signifie « tout token valide peut publier » : très bien pour un émetteur CI restreint par `required-claims`, dangereux pour le SSO de toute l'entreprise.
- `roles` est comparé à ce que lit `claims.roles` ; `permissions` à ce que lit `claims.permissions`.
- Une permission absente n'est accordée à personne. Une entrée vide (`publish: {}`) arrête le serveur : omettez-la plutôt.

#### Vérifier sa configuration

1. `local-registry config` affiche chaque émetteur, son audience et l'origine de ses clés.
2. Au démarrage, le log indique `oauth2 issuer trusted`, puis `oauth2: keys fetched` une fois les clés chargées.
3. Demandez qui vous êtes avec un vrai token :

   ```sh
   printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -fsS -H @- https://registry.corp.example/whoami
   ```

   ```json
   {
     "method": "oauth2",
     "name": "alice",
     "email": "alice@corp.example",
     "subject": "oauth2:corp:8f3c…",
     "scopes": ["read", "publish"],
     "roles": ["lr-publishers", "offline_access"],
     "tokenPermissions": ["openid", "email"]
   }
   ```

   `roles` et `tokenPermissions` montrent ce que le registry a lu dans le token : le moyen le plus rapide de corriger un chemin.

Pour regarder vous-même dans un token, décodez sa partie centrale. Ne collez jamais un token entier dans un chat ou un ticket : c'est un identifiant valide jusqu'à son expiration.

```sh
printf %s "$TOKEN" | jq -R 'split(".")[1] | gsub("-"; "+") | gsub("_"; "/") | @base64d | fromjson'
```

#### Quand un token est refusé

Le client reçoit toujours le même `401 invalid or missing bearer token`, volontairement : un attaquant n'apprend rien. La vraie raison est dans le champ `reason` de l'événement `auth_failed` du [journal d'audit](audit-log.md) :

| `reason` | Ce qu'il faut vérifier |
| --- | --- |
| `expired` | Obtenez un nouveau token. Des horloges décalées de plus d'une minute ? Augmentez `clock-skew`. |
| `audience mismatch` | `audience` doit être égal au `aud` du token, souvent le client id. Consultez les sections des fournisseurs ci-dessous. |
| `unknown issuer "…"` | `issuer` doit être égal au `iss` du token caractère pour caractère (`http` ou `https`, slash final, `/realms/…`). |
| `keys of the issuer unavailable` | Le registry ne joint pas le fournisseur. Le log contient `oauth2: cannot fetch the keys of an issuer` avec la cause. |
| `unknown key id "…"` | Le fournisseur a changé de clés ; le registry les récupère à nouveau dans la minute. |
| `algorithm "…" not allowed for issuer …` | Ajoutez-le à `algorithms`, ou changez la clé de signature du fournisseur. `HS256` et `none` sont toujours refusés. |
| `required claim "…" does not match` | Le token ne vient pas du projet, de la branche… attendus. |
| `subject claim "…" missing` / `ambiguous` | Corrigez `claims.subject`. |
| `bad signature` | Le token a été modifié, ou signé par une autre clé que celle du fournisseur. |

Un token valide sans la bonne permission reçoit `403 permission publish required` à la place, et un événement `permission_denied`.

#### Ce dont le registry s'occupe pour vous

- **Signatures asymétriques uniquement** : `HS256` et compagnie, et le fameux `none`, sont refusés. Les clés RSA doivent faire au moins 2048 bits.
- **HTTPS vers le fournisseur** : les clés sont récupérées en https uniquement (le http simple est permis vers `localhost`, pour les tests). Une redirection vers http est refusée.
- **Un fournisseur en panne n'arrête pas le registry** : il démarre quand même, refuse les tokens de cet émetteur, et réessaie chaque minute. Les clés déjà récupérées sont gardées si une récupération suivante échoue.
- **Les sessions de connexion s'arrêtent avec le token** : avec les [sessions de connexion](security.md#sessions-de-connexion), une session ouverte avec un token ne survit jamais à l'expiration du token.
- **Révocation** : le registry ne consulte pas le fournisseur à chaque requête, donc un token révoqué reste valide jusqu'à son expiration. Gardez des tokens de courte durée (5 à 15 minutes, c'est courant).

### Keycloak

1. Dans votre realm, créez un client `local-registry` (**Clients → Create client**).
   - Pour les personnes : activez **Direct access grants** si vous voulez tester avec un mot de passe, ou laissez vos outils utiliser le parcours navigateur habituel.
   - Pour les machines : activez **Client authentication** et **Service accounts roles**.
2. Par défaut, les access tokens de Keycloak ne sont pas émis pour votre client. Ajoutez une audience : **Clients → local-registry → Client scopes → local-registry-dedicated → Configure a new mapper → Audience**, *Included Client Audience* `local-registry`, *Add to access token* activé.
3. Créez un rôle de realm `lr-publishers` et attribuez-le aux personnes (ou au compte de service) qui publient.

```yaml
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: keycloak
        issuer: https://keycloak.corp.example/realms/main
        audience: [local-registry]
        claims:
          name: preferred_username
          email: email
          roles: realm_access.roles        # rôles de client : resource_access.local-registry.roles
          permissions: scope
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
```

Obtenir un token pour tester :

```sh
TOKEN=$(curl -fsS https://keycloak.corp.example/realms/main/protocol/openid-connect/token \
  -d grant_type=client_credentials -d client_id=local-registry \
  --data-urlencode client_secret="$KEYCLOAK_CLIENT_SECRET" | jq -r .access_token)
```

L'`issuer` est l'URL du realm, sans `/auth` depuis Keycloak 17. Avec des groupes plutôt que des rôles, ajoutez un mapper *Group Membership* nommé `groups` et utilisez `roles: groups` (les valeurs ressemblent à `/lr-publishers` avec *Full group path* activé).

### Casdoor

1. **Applications → Add** : créez `local-registry`. Gardez *Token format* à `JWT`, et cochez les types de grant nécessaires (*Password* pour tester avec un utilisateur, *Client credentials* pour une machine). Notez le client id : Casdoor le met dans `aud`.
2. **Roles → Add** : créez `lr-publishers` dans l'organisation de l'application et ajoutez-y les utilisateurs qui publient. Ou utilisez les **Groups**.

```yaml
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: casdoor
        issuer: https://casdoor.corp.example     # exactement le "issuer" de /.well-known/openid-configuration
        audience: [a1b2c3d4e5f6a7b8c9d0]         # le client id de l'application
        algorithms: [RS256]
        claims:
          name: name
          email: email
          roles: roles.name                      # Casdoor écrit ses rôles sous forme d'objets
          permissions: permissions.name
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers], permissions: [lr-publish]}
```

Obtenir un token pour tester (le mot de passe est lu sans écho) :

```sh
read -rs CASDOOR_PASSWORD
TOKEN=$(curl -fsS https://casdoor.corp.example/api/login/oauth/access_token \
  -d grant_type=password -d scope=openid -d username=alice \
  -d client_id="$CASDOOR_CLIENT_ID" --data-urlencode client_secret="$CASDOOR_CLIENT_SECRET" \
  --data-urlencode password="$CASDOOR_PASSWORD" | jq -r .access_token)
```

Avec des groupes plutôt que des rôles, utilisez `roles: groups` : Casdoor les écrit sous la forme `<organisation>/<groupe>`, par exemple `built-in/lr-publishers`.

### Dex

Dex signe ses ID tokens, dont le `aud` est le client id et dont le claim `groups` liste les groupes de l'utilisateur quand le scope `groups` est demandé.

```yaml
# Configuration de Dex (extrait)
issuer: https://dex.corp.example/dex
staticClients:
  - id: local-registry
    name: Local Registry
    secret: a-changer
    redirectURIs: ["https://registry.corp.example/auth/oidc/dex/callback"]   # pour la connexion OIDC
```

```yaml
# Local Registry
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: dex
        issuer: https://dex.corp.example/dex
        audience: [local-registry]
        claims:
          name: name
          email: email
          roles: groups
        permissions:
          read: {any-token: true}
          publish: {roles: [platform-team]}
```

Utilisez l'`id_token` que renvoie Dex, demandé avec `scope=openid email profile groups`. Pour tester depuis un terminal, activez le grant password dans Dex (`oauth2.passwordConnector`), puis :

```sh
TOKEN=$(curl -fsS -u "local-registry:$DEX_CLIENT_SECRET" https://dex.corp.example/dex/token \
  -d grant_type=password -d scope='openid email profile groups' \
  -d username=alice@corp.example --data-urlencode password="$DEX_PASSWORD" | jq -r .id_token)
```

Les noms de groupes viennent du connecteur de Dex (équipes GitHub, groupes LDAP…) : vérifiez-les avec `/whoami`.

### GitLab CI

Chaque job GitLab peut recevoir un token signé par GitLab, qui décrit le projet et la branche pour lesquels il tourne. Aucun secret à stocker dans le projet.

```yaml
# .gitlab-ci.yml
publish:
  id_tokens:
    REGISTRY_TOKEN:
      aud: https://registry.corp.example
  script:
    - scripts/upload.sh --jwt-token "$REGISTRY_TOKEN" my-product dist/artifacts.json
```

```yaml
# Local Registry
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: gitlab
        issuer: https://gitlab.com                 # ou votre instance, comme https://gitlab.corp.example
        audience: [https://registry.corp.example]
        claims:
          name: project_path
        required-claims:
          namespace_path: platform                 # seulement les projets de ce groupe
          ref_protected: "true"                    # seulement les branches et tags protégés
        permissions:
          publish: {any-token: true}
```

`publishedBy` indique alors `oauth2:gitlab:project_path:platform/app:ref_type:branch:ref:main` : vous savez exactement quel pipeline a publié.

### GitHub Actions

```yaml
# .github/workflows/release.yml (extrait)
permissions:
  id-token: write
  contents: read
steps:
  - name: Publish
    run: |
      TOKEN=$(curl -fsS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
        "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=https://registry.corp.example" | jq -r .value)
      scripts/upload.sh --jwt-token "$TOKEN" my-product dist/artifacts.json
```

```yaml
# Local Registry
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: github
        issuer: https://token.actions.githubusercontent.com
        audience: [https://registry.corp.example]
        algorithms: [RS256]
        claims:
          name: repository
        required-claims:
          repository_owner: my-org
        permissions:
          publish: {any-token: true}
```

> [!IMPORTANT]
> Avec `any-token` sur un émetteur CI, `required-claims` est votre clôture : sans elle, **n'importe quel** dépôt de GitHub ou de GitLab.com pourrait publier. Fixez toujours au moins le propriétaire ou le groupe.

### Plusieurs émetteurs, et le token d'upload

Listez autant d'émetteurs que nécessaire : les personnes via Keycloak, les pipelines via GitLab, chacun avec ses propres permissions. Le registry choisit l'émetteur d'après le `iss` du token. Le token d'upload, s'il est défini, continue de fonctionner : le registry distingue un JWT du token d'upload à leur forme.

`scripts/upload.sh --jwt-token "$TOKEN"` envoie n'importe lequel de ces tokens ; sans l'option, il utilise le token d'upload.

## OIDC

OAuth2, tel que décrit plus haut, vérifie des tokens que vos outils ont déjà obtenus. **OIDC** ajoute l'autre moitié, pour les personnes dans un navigateur : l'interface web les connecte auprès de votre fournisseur d'identité, et les garde connectées avec une [session de connexion](security.md#sessions-de-connexion). Aucun token à copier.

`auth.type: oidc`, c'est OAuth2 plus une connexion. Tout ce qui précède s'applique toujours (émetteurs, claims, permissions), et les tokens de vos pipelines comme le token d'upload continuent de fonctionner. Vous ajoutez un bloc `login` à chaque émetteur avec lequel les personnes se connectent.

Deux façons de se connecter, activées par émetteur :

- **Redirection** (`redirect`, activée par défaut) : l'interface web envoie le navigateur vers la page de connexion du fournisseur, qui le renvoie au registry. Le registry ne voit jamais le mot de passe, et les personnes profitent de tout ce qu'offre la page du fournisseur : double authentification, authentification unique, « Se connecter avec GitHub »…
- **Self-login** (`self-login`, désactivé par défaut) : l'interface web affiche son propre formulaire, et le registry vérifie le nom d'utilisateur et le mot de passe auprès du fournisseur. Consultez [Choisir entre redirection et self-login](#choisir-entre-redirection-et-self-login).

```mermaid
sequenceDiagram
    participant B as Navigateur
    participant R as Local Registry
    participant P as Fournisseur d'identité
    B->>R: GET /auth/oidc/corp/login?return_to=/products
    R-->>B: 302 vers la page de connexion du fournisseur, et un cookie de courte durée
    B->>P: connexion (mot de passe, double authentification…)
    P-->>B: 302 vers /auth/oidc/corp/callback avec un code
    B->>R: GET /auth/oidc/corp/callback?code=…&state=…
    R->>P: échange du code contre un ID token (secret du client, PKCE)
    R->>R: vérification de l'ID token, puis des permissions
    R-->>B: 303 vers l'interface web, avec le cookie de session
```

### Mettre en place OIDC

```yaml
public-url: https://registry.corp.example
auth:
  type: oidc
  session:
    enable: true                             # obligatoire : une connexion ouvre une session
  oauth2:
    issuers:
      - name: corp
        issuer: https://sso.corp.example/realms/main
        audience: [local-registry]           # doit contenir le client-id
        claims:
          name: preferred_username
          email: email
          roles: realm_access.roles
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
        login:
          client-id: local-registry
          client-secret: ${OIDC_CLIENT_SECRET}
          label: SSO de l'entreprise
ui:
  public-url: https://ui.corp.example
```

Chez le fournisseur, enregistrez le callback **exactement** : `https://registry.corp.example/auth/oidc/corp/callback`, c'est-à-dire `public-url`, puis `/auth/oidc/<name>/callback`. Pour proposer la [déconnexion chez le fournisseur](#se-déconnecter-chez-le-fournisseur), enregistrez aussi son adresse de retour : `https://registry.corp.example/auth/oidc/corp/logout/callback`.

| Clé de `login` | Obligatoire | Signification |
| --- | --- | --- |
| `client-id` | oui | Le client enregistré chez le fournisseur. Il doit figurer dans l'`audience` de l'émetteur : les ID tokens sont faits pour lui. |
| `client-secret` | oui | Le secret du client, envoyé au token endpoint du fournisseur (`client_secret_basic`). `${VAR}` est développé. Jamais affiché ni journalisé. Gardez-le hors du fichier avec `${OIDC_CLIENT_SECRET}`. |
| `label` | non | Le texte du bouton de connexion. Défaut : le `name` de l'émetteur. |
| `scopes` | non | Demandés à la connexion. Défaut : `openid, email, profile` ; `openid` est toujours ajouté. Dex demande aussi `groups`. |
| `redirect` | non | La connexion par redirection. Défaut : `true`. |
| `self-login` | non | Le formulaire de connexion de l'interface web. Défaut : `false`. |
| `redirect-url` | non | Où le fournisseur renvoie le navigateur. Défaut : `public-url` suivi de `/auth/oidc/<name>/callback`. En https, ou en http vers `localhost`. |
| `logout-redirect-url` | non | Où le fournisseur renvoie le navigateur après la [déconnexion chez le fournisseur](#se-déconnecter-chez-le-fournisseur) (`post_logout_redirect_uri`). Défaut : `public-url` suivi de `/auth/oidc/<name>/logout/callback`. En https, ou en http vers `localhost`, sans paramètres ; son chemin finit par `/auth/oidc/<name>/logout/callback` (un reverse proxy peut ajouter un préfixe). Sans elle ni `public-url`, la déconnexion chez le fournisseur n'est pas proposée. |

Le serveur refuse de démarrer quand :

- `auth.type: oidc` n'a aucun émetteur avec un bloc `login`, ou pas de `auth.session.enable: true` ;
- un bloc `login` est présent avec un autre `auth.type` ;
- `client-id` n'est pas dans l'`audience`, ou `client-secret` est vide ;
- `redirect` et `self-login` sont tous deux désactivés ;
- une connexion par redirection n'a ni `redirect-url` ni `public-url` ;
- `logout-redirect-url` n'est pas en https (ou en http vers `localhost`), a des paramètres, ou son chemin ne finit pas par `/auth/oidc/<name>/logout/callback`.

**Où arrive le navigateur.** Après la connexion, le navigateur revient sur la page d'où il est parti (`return_to`), dans l'interface web : `ui.public-url`, puis `ui.base-path`, puis cette page. Sans `ui.public-url`, il va sur ce chemin du registry lui-même. Quand la connexion échoue, la même adresse reçoit `?login_error=` :

| `login_error` | Ce qui s'est passé |
| --- | --- |
| `denied` | La personne a refusé, ou annulé, sur la page du fournisseur. |
| `expired` | La connexion a pris plus de 5 minutes, ou a commencé dans un autre navigateur. Ou le navigateur a jeté le cookie de la connexion : consultez la remarque sur Safari dans [Sessions de connexion](security.md#sessions-de-connexion). |
| `failed` | Tout le reste. La `reason` est dans le [journal d'audit](#quand-une-connexion-est-refusée). |

### Choisir entre redirection et self-login

| | Redirection | Self-login |
| --- | --- | --- |
| Qui voit le mot de passe | Le fournisseur seul | Le registry aussi, au passage : il transmet le mot de passe, sans jamais le garder ni le journaliser |
| Double authentification, authentification unique, comptes externes | Oui | Non |
| Réglage chez le fournisseur | Standard flow (authorization code) | Grant password : *Direct access grants* de Keycloak, `passwordConnector` de Dex. Retiré d'OAuth 2.1, absent de nombreux fournisseurs |
| Ce qu'il faut à l'interface web | Un bouton | Un formulaire |

Préférez la redirection. Activez le self-login quand les navigateurs ne peuvent pas atteindre la page du fournisseur, ou dans un laboratoire. Les deux peuvent être activés : l'interface web propose alors les deux. Le self-login est limité comme `POST /auth/session` : 5 échecs en une minute pour un utilisateur et une adresse répondent `429`.

### Ce que contient une session

- **La session suit `auth.session`** : `idle-timeout` et `absolute-timeout`, pas l'expiration de l'ID token.
- **Les rôles sont lus une fois**, dans l'ID token, à la connexion. Ils restent tels quels jusqu'à la fin de la session : un rôle retiré chez le fournisseur prend effet à la connexion suivante. Baissez `absolute-timeout` si c'est important pour vous.
- **Deux déconnexions** : `DELETE /auth/session` termine seulement la session du registry ; la personne reste connectée chez le fournisseur, et la connexion par redirection suivante peut ne pas redemander le mot de passe. La [déconnexion chez le fournisseur](#se-déconnecter-chez-le-fournisseur) termine les deux.
- **Le navigateur peut publier** avec sa session, si ses permissions le permettent : consultez [Écritures avec le cookie](security.md#écritures-avec-le-cookie).

### Se déconnecter chez le fournisseur

Le bouton **Se déconnecter** de l'interface web termine aussi la session chez le fournisseur (OpenID Connect RP-Initiated Logout) quand c'est possible ; sinon, il déconnecte du registry seulement. Consultez les schémas de [Se déconnecter](#5-se-déconnecter). La déconnexion chez le fournisseur est proposée quand :

- le fournisseur annonce un `end_session_endpoint` dans son document de découverte : c'est le cas de Keycloak et de Casdoor, pas de Dex ;
- le registry sait où le fournisseur renvoie le navigateur : `logout-redirect-url`, ou `public-url` suivi de `/auth/oidc/<name>/logout/callback`. Enregistrez cette adresse **exactement** chez le fournisseur (Keycloak : **Valid post logout redirect URIs**).

`GET /capabilities` affiche alors `logout` pour ce fournisseur. Ce qui se passe :

1. L'interface web envoie un formulaire à `POST /auth/oidc/<name>/logout`, avec le `csrfToken` de la session et la page où revenir (`return_to`).
2. Le registry termine la session. Le navigateur poste ensuite l'ID token de la connexion au fournisseur (`id_token_hint`), dans le corps d'un formulaire, jamais dans une URL : le fournisseur déconnecte la personne sans demander de confirmation.
3. Le fournisseur renvoie le navigateur vers `logout-redirect-url` ; le registry le renvoie vers l'interface web, à la page d'où il est parti, avec `?logout=done`.

Pour cela, le registry garde en mémoire l'ID token de chaque session OIDC (1,5 à 3 Ko par session), et ne l'affiche, ne le journalise ni ne l'audite jamais. L'ID token a souvent expiré au moment de la déconnexion (5 minutes chez Keycloak) : la norme demande aux fournisseurs de l'accepter quand même.

Sans session (elle a expiré, ou le registry a redémarré), le navigateur va quand même chez le fournisseur, sans l'ID token : le fournisseur demande une confirmation. Quand la déconnexion est refusée, la session reste ouverte et l'interface web reçoit `?logout_error=failed` : un `csrfToken` faux (un événement `csrf_refused` dans le journal d'audit), une session qui n'est pas une connexion OIDC de ce fournisseur, ou un fournisseur injoignable (le log du serveur dit pourquoi).

### Vérifier la connexion

1. `local-registry config` affiche une ligne par connexion, sans le secret :

   ```
   auth.oauth2.issuers[corp].login   client-id local-registry; redirect on, callback https://registry.corp.example/auth/oidc/corp/callback; self-login off; scopes openid email profile; logout callback https://registry.corp.example/auth/oidc/corp/logout/callback
   ```

   `logout callback none` signifie que la déconnexion chez le fournisseur n'est pas proposée : définissez `public-url` ou `logout-redirect-url`. Que le fournisseur la propose ou non se voit dans `GET /capabilities` une fois le serveur lancé.

2. `GET /capabilities` liste les connexions pour l'interface web, sous `auth.oidc`. Consultez [Connexion OIDC](../reference/api/index.md#connexion-oidc).
3. Dans un navigateur, ouvrez `https://registry.corp.example/auth/oidc/corp/login`, connectez-vous, et vérifiez qui vous êtes : l'interface web l'affiche, ou `GET /whoami` avec le cookie répond `"method": "oidc"` et les `roles` lus dans l'ID token.
4. Avec le self-login activé, depuis un terminal (le mot de passe est lu sans écho) :

   ```sh
   read -rs PASSWORD
   printf '{"username":"alice","password":"%s"}' "$PASSWORD" | curl -fsS -H 'Content-Type: application/json' \
     --data-binary @- https://registry.corp.example/auth/oidc/corp/login
   ```

### Quand une connexion est refusée

Le navigateur reçoit un `login_error`, le self-login un `401 invalid user name or password` générique. La vraie raison est dans le champ `reason` de l'événement `session_login_failed` du [journal d'audit](audit-log.md), à côté de `method: oidc` et de l'`issuer` :

| `reason` | Ce qu'il faut vérifier |
| --- | --- |
| `no state cookie` | Le navigateur n'a pas renvoyé le cookie de la connexion : plus de 5 minutes, un autre navigateur, ou Safari sur `http://localhost`. |
| `state cookie mismatch` | Le callback n'appartient pas à la connexion de ce navigateur : un lien reçu de quelqu'un d'autre, ou deux connexions en même temps. |
| `state unknown, used or expired` | Le callback a été ouvert deux fois, ou après un redémarrage du registry. |
| `iss parameter mismatch`, `issuer mismatch "…"` | Le fournisseur qui a répondu n'est pas celui de la connexion. Vérifiez `issuer`. |
| `issuer answered access_denied` | La personne a refusé (`login_error=denied`). |
| `issuer answered <code>`, `issuer refused: <code>` | Le fournisseur a refusé la requête : souvent un callback qui n'est pas enregistré tel quel (`invalid_request`), un mauvais secret (`invalid_client`), un mauvais mot de passe ou un grant password non autorisé (`invalid_grant`, `unauthorized_client`). |
| `no id_token in the answer (is openid among the scopes?)` | Ajoutez `openid` aux scopes du client chez le fournisseur. |
| `audience mismatch`, `authorized party mismatch` | L'ID token n'a pas été fait pour `client-id`. |
| `nonce mismatch` | L'ID token appartient à une autre connexion. |
| Toute raison de [Quand un token est refusé](#quand-un-token-est-refusé) | L'ID token est vérifié comme un token OAuth2. |

Une connexion qui réussit mais donne trop peu de permissions n'est pas refusée : `/whoami` affiche `scopes: ["read"]` et aucun `roles`. Le fournisseur n'a pas mis les rôles dans l'**ID token** : consultez Keycloak ci-dessous.

### Connexion Keycloak

1. Dans le client `local-registry` : activez **Client authentication** et **Standard flow** (redirection), et **Direct access grants** pour le self-login seulement.
2. **Valid redirect URIs** : le callback, comme `https://registry.corp.example/auth/oidc/keycloak/callback`. **Valid post logout redirect URIs** : le retour de la déconnexion, comme `https://registry.corp.example/auth/oidc/keycloak/logout/callback`. **Web origins** : laissez vide, le navigateur n'appelle jamais Keycloak depuis un script.
3. **Advanced → Proof Key for Code Exchange Code Challenge Method** : `S256`.
4. **Mettez les rôles dans l'ID token.** Keycloak écrit `realm_access.roles` dans l'access token seulement. **Clients → local-registry → Client scopes → local-registry-dedicated → Add mapper → By configuration → User Realm Role** : *Token Claim Name* `realm_access.roles`, *Multivalued* activé, *Add to ID token* activé. Sans lui, tout le monde reçoit les permissions ouvertes à tout token.
5. Copiez le secret depuis **Credentials**, et donnez-le au registry dans `OIDC_CLIENT_SECRET`.

```yaml
      - name: keycloak
        issuer: https://keycloak.corp.example/realms/main
        audience: [local-registry]
        claims:
          name: preferred_username
          email: email
          roles: realm_access.roles
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
        login:
          client-id: local-registry
          client-secret: ${OIDC_CLIENT_SECRET}
          label: Keycloak
```

### Connexion Dex

Enregistrez le callback dans le client statique, et lisez son secret dans l'environnement de Dex avec `secretEnv` plutôt que de l'écrire dans le fichier :

```yaml
# Configuration de Dex (extrait)
staticClients:
  - id: local-registry
    name: Local Registry
    secretEnv: LOCAL_REGISTRY_CLIENT_SECRET
    redirectURIs: ["https://registry.corp.example/auth/oidc/dex/callback"]
oauth2:
  passwordConnector: local     # pour le self-login seulement
```

```yaml
# Local Registry
        login:
          client-id: local-registry
          client-secret: ${DEX_CLIENT_SECRET}
          label: Dex
          scopes: [openid, email, profile, groups]   # sans groups, Dex n'envoie pas les groupes
```

Dex n'a pas d'`end_session_endpoint` : la déconnexion chez le fournisseur n'est pas proposée, et l'interface web ne propose que la déconnexion du registry.

### Connexion Casdoor

Dans l'application, ajoutez le callback aux **Redirect URLs**, et cochez **Authorization code** (et **Password** pour le self-login). Pour la déconnexion chez le fournisseur, ajoutez aussi son adresse de retour (`…/auth/oidc/<name>/logout/callback`) aux **Redirect URLs**. Le client id et le secret sont sur la même page. Après une première connexion, vérifiez avec `/whoami` que le chemin `roles` lit l'ID token comme prévu.

La section `auth.oidc` des anciennes configurations est ignorée : `local-registry config` affiche `set, not read: configure the login of an issuer in auth.oauth2.issuers[].login`. `auth.type: ldap`, prévu pour vérifier les mots de passe auprès d'un annuaire, n'est pas encore implémenté.

## Pour aller plus loin

- [Sécurité](security.md) : le modèle d'ensemble, les lectures protégées, les sessions de connexion, HTTPS et CORS.
- [Journal d'audit](audit-log.md) : le contenu de chaque événement, et comment le parcourir.
- [Configuration](configuration.md) : la place de la section `auth` parmi les autres réglages.

---
title: Authentification
description: Qui peut publier et lire sur votre registry. Le token d'upload, les utilisateurs Basic et les tokens OAuth2 de Keycloak, Casdoor, Dex, GitLab CI ou GitHub Actions, avec des configurations prêtes à l'emploi.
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
- **OIDC** (`auth.type: oidc`) <Soon /> : les personnes se connectent à l'interface web en étant redirigées vers votre fournisseur d'identité, comme avec les boutons « Se connecter avec… ».
  *Pourquoi :* l'option la plus confortable pour un humain dans un navigateur. Pas encore disponible.

Le token d'upload continue de fonctionner à côté de Basic et d'OAuth2 lorsqu'il est défini : pratique pour un vieux pipeline, ou comme clé de secours.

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
| Token OAuth2 | Celles qu'accorde le bloc `permissions` de l'émetteur ; **`read` seulement** sans ce bloc. |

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
    redirectURIs: ["https://registry.corp.example/callback"]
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

## OIDC <Soon />

OAuth2, tel que décrit plus haut, vérifie des tokens que vos outils ont déjà obtenus. **OIDC** ajoutera l'autre moitié : l'interface web enverra les personnes vers la page de connexion de votre fournisseur d'identité, et les ramènera connectées, sans token à copier.

La section `auth.oidc` est acceptée dans le fichier de configuration mais pas encore lue, et `auth.type: oidc` arrête le serveur avec `not implemented yet`. Il en va de même pour `ldap`, prévu pour vérifier les mots de passe auprès d'un annuaire. En attendant, OAuth2 couvre les pipelines et les outils en ligne de commande, et Basic couvre les personnes dans le navigateur.

## Pour aller plus loin

- [Sécurité](security.md) : le modèle d'ensemble, les lectures protégées, les sessions de connexion, HTTPS et CORS.
- [Journal d'audit](audit-log.md) : le contenu de chaque événement, et comment le parcourir.
- [Configuration](configuration.md) : la place de la section `auth` parmi les autres réglages.

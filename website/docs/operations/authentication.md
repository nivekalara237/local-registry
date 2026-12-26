---
title: Authentication
description: Who may publish and read on your registry. The upload token, Basic users, OAuth2 tokens from Keycloak, Casdoor, Dex, GitLab CI or GitHub Actions, and the OIDC login of the web interface, with ready-to-use configurations.
---

A registry is a place where people come to fetch software, and that makes it a target. This page explains, without jargon, how Local Registry decides **who you are** and **what you may do**, and walks you through each method with a configuration you can copy.

## Why it matters

Picture the registry as a shop window. Everyone downstream trusts what they find there: they download a binary, run it, maybe ship it to production. Three things can go wrong:

- **Someone publishes what they should not.** A stolen secret, and an attacker can slip a poisoned version into the window. This is the scary one: it reaches every user of your software. It is called a *supply chain attack*.
- **Someone reads what they should not.** If your releases are internal, a leak exposes code, names of customers, or simply things that were not meant to be public.
- **Nobody knows who did what.** Without a name on each publication, an incident turns into guesswork.

Local Registry answers these with three ideas:

1. **Authentication**: every request that changes something carries credentials: a token, a password, or a token signed by your identity provider.
2. **Permissions**: once it knows who you are, the server checks that you may do *this*: read, publish…
3. **Traces**: every publication records who made it (`publishedBy` in `release.json`), and the [audit log](audit-log.md) keeps every attempt, refused ones included.

Two safety nets complete the picture: a published version can never be changed through the API, and every file carries a sha256 checksum that clients verify (see [Integrity](../concepts/integrity.md)).

> [!TIP]
> Whatever method you pick, put the server behind **HTTPS**. Credentials sent over plain http can be read by anyone on the way. See [HTTPS](security.md#https).

## The methods at a glance

You choose the method with `auth.type` in the [configuration file](configuration.md#configuration-file).

- **Token** (`auth.type: token`, the default): one shared secret, the *upload token*, that every publisher presents.
  *Why:* the simplest thing that works. Perfect for a single CI pipeline, a home lab, or to get started in five minutes.
- **Basic** (`auth.type: basic`): each person has a user name and a password, listed in the configuration or in a users file.
  *Why:* you want to know *who* published, and give each person their own rights, without running an identity server.
- **OAuth2** (`auth.type: oauth2`): publishers send a token signed by an identity provider you already run (Keycloak, Casdoor, Dex…) or by your CI (GitLab, GitHub Actions). The registry checks the signature, it never sees a password.
  *Why:* people and machines keep a single account, managed in one place: leave the company, lose access everywhere. CI pipelines get short-lived tokens instead of a long-lived secret.
- **OIDC** (`auth.type: oidc`): OAuth2, plus a login for people in the web interface. They are sent to your identity provider's login page, like "Sign in with…" buttons, and come back logged in.
  *Why:* the most comfortable option for humans in a browser: single sign-on, multi-factor, no password nor token handled by the registry.

The upload token keeps working next to Basic and OAuth2 when one is set: handy for an old pipeline, or as an emergency key.

## Step by step: logging in and out

This section follows a person, or a pipeline, from the first request to the logout, method by method, from the simplest to the most complete. The details of each setting come further down the page.

### 1. A tool with a token or a password (Token, Basic)

A tool such as `curl`, a script or a CI job has nothing to "log in" to: **every request carries the credentials**, and the registry checks them each time.

```mermaid
sequenceDiagram
    participant C as Tool (curl, CI, script)
    participant R as Local Registry
    C->>R: PUT …/files/app.tar.gz with Authorization: Bearer <token> or Basic <user:password>
    R->>R: who is it? may they publish?
    R-->>C: 201 Created (or 401 bad credentials, 403 missing permission)
```

There is no logout: stop sending the credentials. To take access away, change the token or remove the user, then restart the server.

### 2. A tool with a token from your provider (OAuth2)

Same thing, except that the token comes from your identity provider or your CI, and expires after a few minutes. The tool asks the provider for a fresh token, then sends it on each request; the registry checks the signature locally. See the diagram in [OAuth2](#oauth2).

### 3. A person in the web interface: the login session

A browser does not send a password with every click. It **logs in once** and gets a cookie, the *login session* (`auth.session.enable: true`):

```mermaid
sequenceDiagram
    participant B as Browser (web interface)
    participant R as Local Registry
    B->>R: POST /auth/session with Basic or Bearer, once
    R-->>B: 200: who you are, a csrfToken, and the session cookie
    B->>R: GET /products (the cookie alone)
    R-->>B: 200
    B->>R: PUT …/files/app.tar.gz (the cookie + X-CSRF-Token)
    R-->>B: 201
    B->>R: DELETE /auth/session (log out)
    R-->>B: 204, cookie cleared
```

- The cookie alone is enough to **read**. To **write**, the page also sends the `csrfToken` it received at the login: a page of another site makes the browser send the cookie, but cannot read that token.
- The session ends at the logout, after `idle-timeout` without use (1 hour), after `absolute-timeout` (24 hours), or when the server restarts.

See [Login sessions](security.md#login-sessions).

### 4. A person with your provider's login page (OIDC)

With OIDC, the person logs in **at the provider** (Keycloak, Casdoor, Dex…), and the registry opens the same login session as above. There are two ways in:

- **Redirect** (recommended): the browser goes to the provider's login page and comes back. The registry never sees the password. See the diagram in [OIDC](#oidc).
- **Self-login**: the web interface shows its own form, and the registry checks the password with the provider:

```mermaid
sequenceDiagram
    participant B as Browser (web interface)
    participant R as Local Registry
    participant P as Identity provider
    B->>R: POST /auth/oidc/corp/login {"username", "password"}
    R->>P: check them (password grant, client secret)
    P-->>R: ID token
    R->>R: check the ID token, read the roles, keep the ID token in the session
    R-->>B: 200: who you are, a csrfToken, and the session cookie
```

Either way, the roles are read **once**, at the login, and the session then follows `auth.session`, not the expiry of the ID token: being still logged in an hour later is expected.

### 5. Logging out

The web interface has a single **Log out** button. What it does depends on the session:

| Session | What the button does |
| --- | --- |
| Token, Basic, or an OIDC provider without logout (Dex) | Logs out of the registry only (`DELETE /auth/session`). |
| OIDC, with a provider that offers the logout (Keycloak, Casdoor) | Logs out of the registry **and** of the provider. |

The logout of the registry only:

```mermaid
sequenceDiagram
    participant B as Browser (web interface)
    participant R as Local Registry
    B->>R: DELETE /auth/session
    R-->>B: 204, cookie cleared
    Note over B: still logged in at the provider: the next redirect login may not ask for the password
```

The logout at the provider too:

```mermaid
sequenceDiagram
    participant B as Browser (web interface)
    participant R as Local Registry
    participant P as Identity provider
    B->>R: POST /auth/oidc/corp/logout (form: csrf_token, return_to)
    R->>R: check the origin and the csrfToken, end the session
    R-->>B: 200: a page that posts the ID token to the provider at once
    B->>P: POST end_session_endpoint (id_token_hint, client_id, state…)
    P->>P: end the session at the provider
    P-->>B: 302 to /auth/oidc/corp/logout/callback?state=…
    B->>R: GET /auth/oidc/corp/logout/callback?state=…
    R-->>B: 303 to the web interface with ?logout=done
```

If something goes wrong (a wrong `csrfToken`, the provider out of reach), the browser comes back with `?logout_error=failed` and the session stays open: the web interface then offers the logout of the registry alone. See [Log out at the provider](#log-out-at-the-provider) for the setup.

## Permissions

Knowing *who* you are is half of the job. The server then checks *what* you may do with four permissions:

| Permission | What it allows |
| --- | --- |
| `read` | Read the catalogue and download files, when reads are protected (`--anonymous-read=false`). |
| `publish` | Upload files and publish a version (including the [large file uploads](../guides/publish-large-files.md)). |
| `delete` | Reserved for the deletion of versions. No route uses it yet. |
| `update-product` | Reserved for changes to a product. No route uses it yet. |

Who gets what:

| Method | Permissions |
| --- | --- |
| Upload token | All of them: it is the administrator's key. |
| Basic user | Those listed in its `scopes`; **`read` only** when it has none. |
| OAuth2 token, OIDC login | Those the issuer's `permissions` block grants; **`read` only** without that block. An OIDC login reads them in the ID token. |

A few rules that save surprises:

- **Reads are public by default.** `read` only matters with `--anonymous-read=false`. See [Protect the reads](security.md#protect-the-reads).
- **Writing does not need `read`.** A CI pipeline with `publish` alone can upload and publish, without being able to browse the registry.
- **`/whoami` needs no permission**: any valid credential may ask who it is.
- **A typo stops the server.** `scopes: [read, pubish]` does not silently drop a right: the server refuses to start and names the culprit.
- A caller without the permission gets `403 permission publish required`, and the [audit log](audit-log.md) records a `permission_denied` event with who tried and what was missing.

To check what a credential is worth, ask the server:

```sh
curl -u alice:the-password https://registry.corp.example/whoami
```

```json
{
  "method": "basic",
  "name": "alice",
  "subject": "basic:alice",
  "scopes": ["read", "publish"]
}
```

`scopes` in this answer lists the permissions granted, whatever the method.

## Token

The upload token is a single secret shared by every publisher. The server compares it in constant time and never prints it.

### Set it up

1. Generate a long random value:

   ```sh
   openssl rand -hex 32
   ```

2. Give it to the server, through the environment (it wins over the file):

   ```sh
   export LOCAL_REGISTRY_UPLOAD_TOKEN='paste-the-value-here'
   local-registry serve --asset-path /srv/registry
   ```

   or in the configuration file, kept in mode `0600`:

   ```yaml
   auth:
     type: token          # the default, you may leave it out
     token:
       value: paste-the-value-here
   ```

   The older `upload-token` key still works but may be deprecated; both in the same file stop the server. There is no command-line flag on purpose: flags show in `ps`.

3. Hand the same value to whatever publishes: a masked CI variable, a Kubernetes `Secret`, a secret manager.

Without any token (and without users), the registry is read-only: upload routes answer `403 upload is disabled: no token configured`. That is exactly what you want for a mirror.

### Use it

```sh
# With the helper script: it sends LOCAL_REGISTRY_UPLOAD_TOKEN on stdin, never on a command line
LOCAL_REGISTRY_URL=https://registry.corp.example scripts/upload.sh my-product dist/artifacts.json

# With curl: send the header on standard input
printf 'Authorization: Bearer %s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" |
  curl -fsS -H @- https://registry.corp.example/whoami
```

[`localrectl`](../reference/localrectl.md) reads it from `LOCAL_REGISTRY_UPLOAD_TOKEN` too.

### Recognise it in the logs

Logs, the audit log, `local-registry config` and `publishedBy` show a fingerprint instead of the token: its `token_id`, the first 12 hex digits of its sha256.

```sh
printf %s "$LOCAL_REGISTRY_UPLOAD_TOKEN" | shasum -a 256 | cut -c1-12
```

### Rotate it

The server reads the token at startup. Generate a new one, update the server's configuration and restart it (staged uploads survive), then update your pipelines. The old token gets `401` from then on, and the new `token_id` tells the publications apart.

> [!WARNING]
> One token for everybody means one leak exposes everybody, and the logs cannot tell two publishers apart. As soon as several people or pipelines publish, move to Basic or OAuth2, and keep the token for emergencies.

## Basic authentication

Each publisher gets a user name, a password and a list of permissions. Clients send them in the standard `Authorization: Basic` header, which every tool understands (`curl -u`, browsers, HTTP libraries).

### Set it up

1. Encode each password in base64. Use `printf`, not `echo`, which adds a newline and changes the result:

   ```sh
   printf '%s' 'the-password' | base64
   ```

   On Windows: `[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('the-password'))`.

2. Declare the users in the configuration file, in a separate file, or both:

   ```yaml
   auth:
     type: basic
     token:
       value: ${LOCAL_REGISTRY_UPLOAD_TOKEN}   # optional: the token keeps working next to the users
     basic:
       users:
         - username: alice
           password: ${ALICE_PASSWORD}         # the base64 value, read from the environment
           scopes: [read, publish]
         - username: bob                       # no scopes: read only
           password: Ym9iLXNlY3JldA==
       file: /etc/local-registry/users.csv
   ```

   The users file is picked by its extension:

   - `.csv`: `username,password,scopes`, an optional header line, the scopes in quotes:

     ```csv
     username,password,scopes
     carol,Y2Fyb2wtcHc=,"read,publish"
     ci-nightly,bmlnaHRseQ==,publish
     ```

   - `.json` or `.yaml`: a list of users with the same keys as above.

3. Start the server. `local-registry config` lists the user names (never a password) so you can check what was loaded.

Good to know:

- `scopes` may also be called `permissions` (set one of the two). It is a list or a comma-separated string: `scopes: read, publish`.
- `${VAR}` is replaced in `password` and `file`. An unset variable stops the server, so a missing secret never turns into an empty password.
- A user name is unique and contains no `:`. A password that is not valid base64 stops the server.
- The audit log and `publishedBy` name the user `basic:<user name>`.

> [!WARNING]
> Passwords are stored **encoded, not hashed**: anyone who reads the file can decode them. Keep the configuration and users files in mode `0600`, owned by the service user, and always use HTTPS: Basic sends the password with every request.

### Use it

```sh
curl -u alice:the-password https://registry.corp.example/whoami

LOCAL_REGISTRY_URL=https://registry.corp.example \
  scripts/upload.sh --basic "alice:$ALICE_PLAIN_PASSWORD" my-product dist/artifacts.json
```

Clients send the plain password; the server encodes it and compares. A wrong password gets `401 invalid or missing credentials: send Basic or Bearer`, and the browser of the web interface can log in once with a [login session](security.md#login-sessions).

To change a password or remove a user, edit the file and restart the server.

## OAuth2

With OAuth2, the registry does not manage accounts at all. Your identity provider does. Publishers obtain a **signed token** (a JWT) from it and send it as `Authorization: Bearer <token>`. The registry only checks three things: the signature is genuine, the token was made for it, and it has not expired. Then it reads who the caller is and what roles they hold.

```mermaid
sequenceDiagram
    participant C as Publisher (person or CI)
    participant P as Identity provider
    participant R as Local Registry
    R->>P: at startup, then every hour: fetch the public keys
    C->>P: log in (password, client secret, CI identity…)
    P-->>C: signed token, valid a few minutes
    C->>R: PUT …/files/app.tar.gz, Authorization: Bearer <token>
    R->>R: check signature, issuer, audience, expiry, then permissions
    R-->>C: 201 Created
```

Nothing is sent to the provider per request: the check is local, with keys kept in memory. The registry contacts the provider at startup, then once an hour to follow key rotations, and at most once a minute when a token names a key it does not know yet.

### Set it up

The configuration lists the **issuers** you trust, one block each:

```yaml
auth:
  type: oauth2
  token:
    value: ${LOCAL_REGISTRY_UPLOAD_TOKEN}   # optional: the upload token keeps working next to the tokens
  oauth2:
    issuers:
      - name: corp                           # short name: appears in the logs and in publishedBy
        issuer: https://sso.corp.example/realms/main
        audience: [local-registry]           # the token must be made for us
        claims:
          name: preferred_username
          email: email
          roles: realm_access.roles
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
```

That is enough for most providers: the keys are found automatically through the provider's discovery document (`<issuer>/.well-known/openid-configuration`).

#### Issuer keys

| Key | Required | What it means |
| --- | --- | --- |
| `name` | yes | A short name, lowercase letters, digits and `-`. The caller becomes `oauth2:<name>:<sub>`. |
| `issuer` | yes | Compared **exactly** with the token's `iss` claim, trailing slash included. Copy it from the provider's discovery document. |
| `audience` | yes | One or more values; the token's `aud` must contain one. It stops a token made for another application from being accepted here. |
| `jwks-url` | no | Where the public keys are, when discovery is not available. |
| `public-key-file` | no | A PEM file of public keys, for a provider the registry cannot reach. Read once at startup; `${VAR}` is expanded. |
| `algorithms` | no | Accepted signature algorithms. Default: `RS256, RS384, RS512, PS256, ES256, ES384, EdDSA`. |
| `claims` | no | Where to read the caller's details in the token. See [Reading the token](#reading-the-token). |
| `permissions` | no | Which tokens get which permission. Without it: `read` only. See [Granting permissions](#granting-permissions). |
| `required-claims` | no | Claims that must hold a given value, such as `namespace_path: platform`. Otherwise the token is refused. |

And three global settings, rarely needed:

| Key | Default | What it means |
| --- | --- | --- |
| `auth.oauth2.clock-skew` | `60s` | Tolerance on the token's dates, for clocks that drift. |
| `auth.oauth2.jwks-refresh` | `1h` | How often the keys are fetched again. |
| `auth.oauth2.token.max-size` | `16384` | A longer token is refused without being read. |

`auth.type: jwt` is accepted as another name for `oauth2`.

#### Reading the token

A token is a small JSON document. `claims` tells the registry where to look in it, with a path:

| Key | Default | Example of path |
| --- | --- | --- |
| `subject` | `sub` | The stable identifier of the caller. Required in the token. |
| `name` | the subject | `preferred_username`, `name`, `project_path` |
| `email` | — | `email` |
| `roles` | — | `realm_access.roles`, `groups`, `roles.name` |
| `permissions` | — | `scope`, `scp`, `permissions.name` |

How paths work:

- A dot goes one level down: `realm_access.roles` reads `{"realm_access": {"roles": [...]}}`.
- **Through a list, the path applies to each element.** `roles.name` on `{"roles": [{"name": "admin"}, {"name": "dev"}]}` gives `admin` and `dev`. This is how Casdoor writes its roles.
- A name holding a dot goes in brackets: `["https://corp.example/groups"]`.
- For `roles` and `permissions`: a list keeps its values; a single string is split on spaces (`"openid lr-publish"` gives two values, the usual form of `scope`); an object gives its keys. Values met twice count once.
- For `subject`, `name` and `email`, the path must lead to exactly one value. Two values for the subject refuse the token, to stay unambiguous.
- A missing path is not an error: the caller simply has no roles, and gets the permissions open to any token.

#### Granting permissions

Each permission lists who gets it. One match is enough:

```yaml
permissions:
  read:
    any-token: true                 # every valid token of this issuer
  publish:
    roles: [lr-publishers]          # a role or group of the token…
    permissions: [lr-publish]       # …or one of its permissions / scopes
  delete:
    roles: lr-admins                # a single value works too
```

- `any-token: true` works on any permission. `publish: {any-token: true}` means "every valid token may publish": fine for a CI issuer restricted with `required-claims`, dangerous for a company-wide SSO.
- `roles` is compared with what `claims.roles` reads; `permissions` with what `claims.permissions` reads.
- A permission left out is granted to nobody. An empty entry (`publish: {}`) stops the server: leave it out instead.

#### Check your setup

1. `local-registry config` shows each issuer, its audience and where its keys come from.
2. At startup the log says `oauth2 issuer trusted`, then `oauth2: keys fetched` once the keys are in.
3. Ask who you are with a real token:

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

   `roles` and `tokenPermissions` show what the registry read in the token: the fastest way to fix a wrong path.

To look inside a token yourself, decode its middle part. Never paste a whole token in a chat or a ticket: it is a valid credential until it expires.

```sh
printf %s "$TOKEN" | jq -R 'split(".")[1] | gsub("-"; "+") | gsub("_"; "/") | @base64d | fromjson'
```

#### When a token is refused

The client always gets the same `401 invalid or missing bearer token`, on purpose: an attacker learns nothing. The real reason is in the `reason` field of the `auth_failed` event of the [audit log](audit-log.md):

| `reason` | What to check |
| --- | --- |
| `expired` | Get a new token. Clocks more than a minute apart? Raise `clock-skew`. |
| `audience mismatch` | `audience` must equal the token's `aud`, often the client id. See the provider sections below. |
| `unknown issuer "…"` | `issuer` must equal the token's `iss` character for character (`http` vs `https`, trailing slash, `/realms/…`). |
| `keys of the issuer unavailable` | The registry cannot reach the provider. The log holds `oauth2: cannot fetch the keys of an issuer` with the cause. |
| `unknown key id "…"` | The provider rotated its keys; the registry fetches them again within a minute. |
| `algorithm "…" not allowed for issuer …` | Add it to `algorithms`, or change the provider's signing key. `HS256` and `none` are always refused. |
| `required claim "…" does not match` | The token does not come from the expected project, branch… |
| `subject claim "…" missing` / `ambiguous` | Fix `claims.subject`. |
| `bad signature` | The token was altered, or signed by another key than the provider's. |

A valid token without the right permission gets `403 permission publish required` instead, and a `permission_denied` event.

#### Things the registry takes care of

- **Only asymmetric signatures**: `HS256` and friends, and the infamous `none`, are refused. RSA keys need at least 2048 bits.
- **HTTPS to the provider**: keys are fetched over https only (plain http is allowed towards `localhost`, for tests). A redirect to http is refused.
- **A provider down does not stop the registry**: it starts anyway, refuses that issuer's tokens, and retries every minute. Keys already fetched are kept if a later fetch fails.
- **Login sessions end with the token**: with [login sessions](security.md#login-sessions), a session opened with a token never outlives the token's expiry.
- **Revocation**: the registry does not ask the provider on every request, so a revoked token stays valid until it expires. Keep tokens short-lived (5 to 15 minutes is common).

### Keycloak

1. In your realm, create a client `local-registry` (**Clients → Create client**).
   - For people: turn on **Direct access grants** if you want to test with a password, or let your tools use the usual browser flow.
   - For machines: turn on **Client authentication** and **Service accounts roles**.
2. Keycloak access tokens are not made for your client by default. Add an audience: **Clients → local-registry → Client scopes → local-registry-dedicated → Configure a new mapper → Audience**, *Included Client Audience* `local-registry`, *Add to access token* on.
3. Create a realm role `lr-publishers` and give it to the people (or to the service account) who publish.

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
          roles: realm_access.roles        # client roles: resource_access.local-registry.roles
          permissions: scope
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers]}
```

Get a token for a test:

```sh
TOKEN=$(curl -fsS https://keycloak.corp.example/realms/main/protocol/openid-connect/token \
  -d grant_type=client_credentials -d client_id=local-registry \
  --data-urlencode client_secret="$KEYCLOAK_CLIENT_SECRET" | jq -r .access_token)
```

The `issuer` is the realm URL, without `/auth` since Keycloak 17. With groups instead of roles, add a *Group Membership* mapper named `groups` and use `roles: groups` (values look like `/lr-publishers` with *Full group path* on).

### Casdoor

1. **Applications → Add**: create `local-registry`. Keep *Token format* `JWT`, and tick the grant types you need (*Password* to test with a user, *Client credentials* for a machine). Note the client id: Casdoor puts it in `aud`.
2. **Roles → Add**: create `lr-publishers` in the application's organisation and add the users who publish. Or use **Groups**.

```yaml
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: casdoor
        issuer: https://casdoor.corp.example     # exactly the "issuer" of /.well-known/openid-configuration
        audience: [a1b2c3d4e5f6a7b8c9d0]         # the client id of the application
        algorithms: [RS256]
        claims:
          name: name
          email: email
          roles: roles.name                      # Casdoor writes roles as objects
          permissions: permissions.name
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers], permissions: [lr-publish]}
```

Get a token for a test (the password is read without echo):

```sh
read -rs CASDOOR_PASSWORD
TOKEN=$(curl -fsS https://casdoor.corp.example/api/login/oauth/access_token \
  -d grant_type=password -d scope=openid -d username=alice \
  -d client_id="$CASDOOR_CLIENT_ID" --data-urlencode client_secret="$CASDOOR_CLIENT_SECRET" \
  --data-urlencode password="$CASDOOR_PASSWORD" | jq -r .access_token)
```

With groups rather than roles, use `roles: groups`: Casdoor writes them as `<organisation>/<group>`, such as `built-in/lr-publishers`.

### Dex

Dex signs its ID tokens, whose `aud` is the client id and whose `groups` claim lists the groups of the user when the `groups` scope is asked for.

```yaml
# Dex configuration (extract)
issuer: https://dex.corp.example/dex
staticClients:
  - id: local-registry
    name: Local Registry
    secret: change-me
    redirectURIs: ["https://registry.corp.example/auth/oidc/dex/callback"]   # for the OIDC login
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

Use the `id_token` that Dex returns, asked with `scope=openid email profile groups`. To test from a terminal, enable the password grant in Dex (`oauth2.passwordConnector`), then:

```sh
TOKEN=$(curl -fsS -u "local-registry:$DEX_CLIENT_SECRET" https://dex.corp.example/dex/token \
  -d grant_type=password -d scope='openid email profile groups' \
  -d username=alice@corp.example --data-urlencode password="$DEX_PASSWORD" | jq -r .id_token)
```

Group names come from Dex's connector (GitHub teams, LDAP groups…): check them with `/whoami`.

### GitLab CI

Every GitLab job can receive a token signed by GitLab, describing the project and branch it runs for. No secret to store in the project.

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
        issuer: https://gitlab.com                 # or your instance, such as https://gitlab.corp.example
        audience: [https://registry.corp.example]
        claims:
          name: project_path
        required-claims:
          namespace_path: platform                 # only the projects of this group
          ref_protected: "true"                    # only protected branches and tags
        permissions:
          publish: {any-token: true}
```

`publishedBy` then reads `oauth2:gitlab:project_path:platform/app:ref_type:branch:ref:main`: you know exactly which pipeline published.

### GitHub Actions

```yaml
# .github/workflows/release.yml (extract)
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
> With `any-token` on a CI issuer, `required-claims` is your fence: without it, **any** repository of GitHub or GitLab.com could publish. Always pin at least the owner or the group.

### Several issuers, and the upload token

List as many issuers as you need: people through Keycloak, pipelines through GitLab, each with its own permissions. The registry picks the issuer from the token's `iss`. The upload token, when set, keeps working: the registry tells a JWT and the token apart by their shape.

`scripts/upload.sh --jwt-token "$TOKEN"` sends any of these tokens; without the option it falls back to the upload token.

## OIDC

OAuth2, as described above, checks tokens that your tools already obtained. **OIDC** adds the other half, for people in a browser: the web interface logs them in with your identity provider, and keeps them logged in with a [login session](security.md#login-sessions). No token to copy around.

`auth.type: oidc` is OAuth2 plus a login. Everything above still applies (issuers, claims, permissions), and the tokens of your pipelines and the upload token keep working. You add a `login` block to each issuer people log in with.

There are two ways to log in, enabled per issuer:

- **Redirect** (`redirect`, on by default): the web interface sends the browser to the provider's login page, which sends it back to the registry. The registry never sees the password, and people get everything the provider's page offers: multi-factor, single sign-on, "Sign in with GitHub"…
- **Self-login** (`self-login`, off by default): the web interface shows its own form, and the registry checks the user name and the password with the provider. See [Redirect or self-login?](#redirect-or-self-login).

```mermaid
sequenceDiagram
    participant B as Browser
    participant R as Local Registry
    participant P as Identity provider
    B->>R: GET /auth/oidc/corp/login?return_to=/products
    R-->>B: 302 to the provider's login page, and a short-lived cookie
    B->>P: log in (password, multi-factor…)
    P-->>B: 302 to /auth/oidc/corp/callback with a code
    B->>R: GET /auth/oidc/corp/callback?code=…&state=…
    R->>P: trade the code for an ID token (client secret, PKCE)
    R->>R: check the ID token, then the permissions
    R-->>B: 303 to the web interface, with the session cookie
```

### Set it up

```yaml
public-url: https://registry.corp.example
auth:
  type: oidc
  session:
    enable: true                             # required: a login opens a session
  oauth2:
    issuers:
      - name: corp
        issuer: https://sso.corp.example/realms/main
        audience: [local-registry]           # must hold the client-id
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
          label: Corporate SSO
ui:
  public-url: https://ui.corp.example
```

At the provider, register the callback **exactly**: `https://registry.corp.example/auth/oidc/corp/callback`, that is `public-url`, then `/auth/oidc/<name>/callback`. To offer the [logout at the provider](#log-out-at-the-provider), register its return address too: `https://registry.corp.example/auth/oidc/corp/logout/callback`.

| Key of `login` | Required | What it means |
| --- | --- | --- |
| `client-id` | yes | The client registered at the provider. It must be in the issuer's `audience`: the ID tokens are made for it. |
| `client-secret` | yes | The secret of the client, sent to the provider's token endpoint (`client_secret_basic`). `${VAR}` is expanded. Never printed nor logged. Keep it out of the file with `${OIDC_CLIENT_SECRET}`. |
| `label` | no | The text of the login button. Default: the issuer's `name`. |
| `scopes` | no | Asked for at the login. Default: `openid, email, profile`; `openid` is always added. Dex needs `groups` too. |
| `redirect` | no | The login by redirect. Default: `true`. |
| `self-login` | no | The login form of the web interface. Default: `false`. |
| `redirect-url` | no | Where the provider sends the browser back. Default: `public-url` followed by `/auth/oidc/<name>/callback`. https, or http towards `localhost`. |
| `logout-redirect-url` | no | Where the provider sends the browser back after the [logout at the provider](#log-out-at-the-provider) (`post_logout_redirect_uri`). Default: `public-url` followed by `/auth/oidc/<name>/logout/callback`. https, or http towards `localhost`, without query; its path ends with `/auth/oidc/<name>/logout/callback` (a reverse proxy may add a prefix). Without it nor `public-url`, the logout at the provider is not offered. |

The server refuses to start when:

- `auth.type: oidc` has no issuer with a `login` block, or no `auth.session.enable: true`;
- a `login` block is set with another `auth.type`;
- `client-id` is not in the `audience`, or `client-secret` is empty;
- `redirect` and `self-login` are both off;
- a redirect login has neither `redirect-url` nor `public-url`;
- `logout-redirect-url` is not https (or http towards `localhost`), has a query, or its path does not end with `/auth/oidc/<name>/logout/callback`.

**Where the browser lands.** After the login, the browser goes back to the page it started from (`return_to`), in the web interface: `ui.public-url`, then `ui.base-path`, then that page. Without `ui.public-url`, it goes to that path on the registry itself. When the login fails, the same address gets `?login_error=`:

| `login_error` | What happened |
| --- | --- |
| `denied` | The person refused, or cancelled, on the provider's page. |
| `expired` | The login took more than 5 minutes, or was started in another browser. Or the browser dropped the cookie of the login: see the Safari note in [Login sessions](security.md#login-sessions). |
| `failed` | Anything else. The `reason` is in the [audit log](#when-a-login-is-refused). |

### Redirect or self-login?

| | Redirect | Self-login |
| --- | --- | --- |
| Who sees the password | The provider only | The registry too, in transit: it forwards the password, and never keeps nor logs it |
| Multi-factor, single sign-on, external accounts | Yes | No |
| Provider setting | Standard flow (authorization code) | Password grant: Keycloak *Direct access grants*, Dex `passwordConnector`. Removed from OAuth 2.1, missing from many providers |
| The web interface needs | A button | A form |

Prefer the redirect. Turn on the self-login when browsers cannot reach the provider's page, or in a lab. Both can be on: the web interface then shows both. The self-login is limited like `POST /auth/session`: 5 failures in a minute for one user and one address answer `429`.

### What a session holds

- **The session follows `auth.session`**: `idle-timeout` and `absolute-timeout`, not the expiry of the ID token.
- **Roles are read once**, from the ID token, at the login. They stay as they were until the session ends: a role removed at the provider takes effect at the next login. Lower `absolute-timeout` if that matters to you.
- **Two logouts**: `DELETE /auth/session` ends the session of the registry only; the person stays logged in at the provider, so the next redirect login may not ask for the password. The [logout at the provider](#log-out-at-the-provider) ends both.
- **The browser may publish** with its session, if its permissions allow it: see [Writes with the cookie](security.md#writes-with-the-cookie).

### Log out at the provider

The **Log out** button of the web interface also ends the session at the provider (OpenID Connect RP-Initiated Logout) when it can; otherwise it logs out of the registry only. See the diagrams in [Logging out](#5-logging-out). The logout at the provider is offered when:

- the provider announces an `end_session_endpoint` in its discovery document: Keycloak and Casdoor do, Dex does not;
- the registry knows where the provider sends the browser back: `logout-redirect-url`, or `public-url` followed by `/auth/oidc/<name>/logout/callback`. Register this address **exactly** at the provider (Keycloak: **Valid post logout redirect URIs**).

`GET /capabilities` then shows `logout` for this provider. What happens:

1. The web interface submits a form to `POST /auth/oidc/<name>/logout`, with the `csrfToken` of the session and the page to come back to (`return_to`).
2. The registry ends the session. The browser then posts the ID token of the login to the provider (`id_token_hint`), in the body of a form, never in a URL: the provider logs the person out without asking.
3. The provider sends the browser back to `logout-redirect-url`; the registry sends it on to the web interface, at the page it started from, with `?logout=done`.

For this, the registry keeps the ID token of each OIDC session in memory (1.5 to 3 KB a session), and never shows, logs nor audits it. The ID token has often expired at the logout (5 minutes at Keycloak): the standard asks providers to accept it anyway.

Without a session (it expired, or the registry restarted), the browser still goes to the provider, without the ID token: the provider asks the person to confirm. When the logout is refused, the session stays, and the web interface gets `?logout_error=failed`: a wrong `csrfToken` (a `csrf_refused` event in the audit log), a session that is not an OIDC login of this provider, or a provider out of reach (the server log says why).

### Check the login

1. `local-registry config` shows one line per login, without the secret:

   ```
   auth.oauth2.issuers[corp].login   client-id local-registry; redirect on, callback https://registry.corp.example/auth/oidc/corp/callback; self-login off; scopes openid email profile; logout callback https://registry.corp.example/auth/oidc/corp/logout/callback
   ```

   `logout callback none` means the logout at the provider is not offered: set `public-url` or `logout-redirect-url`. Whether the provider offers it shows in `GET /capabilities` once the server runs.

2. `GET /capabilities` lists the logins for the web interface, under `auth.oidc`. See [OIDC login](../reference/api/index.md#oidc-login).
3. In a browser, open `https://registry.corp.example/auth/oidc/corp/login`, log in, and check who you are: the web interface shows it, or `GET /whoami` with the cookie answers `"method": "oidc"` and the `roles` read in the ID token.
4. With the self-login on, from a terminal (the password is read without echo):

   ```sh
   read -rs PASSWORD
   printf '{"username":"alice","password":"%s"}' "$PASSWORD" | curl -fsS -H 'Content-Type: application/json' \
     --data-binary @- https://registry.corp.example/auth/oidc/corp/login
   ```

### When a login is refused

The browser gets a `login_error`, the self-login a generic `401 invalid user name or password`. The real reason is in the `reason` field of the `session_login_failed` event of the [audit log](audit-log.md), next to `method: oidc` and the `issuer`:

| `reason` | What to check |
| --- | --- |
| `no state cookie` | The browser did not send back the cookie of the login: more than 5 minutes, another browser, or Safari on `http://localhost`. |
| `state cookie mismatch` | The callback does not belong to the login of this browser: a link received from someone else, or two logins at once. |
| `state unknown, used or expired` | The callback was opened twice, or after a restart of the registry. |
| `iss parameter mismatch`, `issuer mismatch "…"` | The provider that answered is not the one of the login. Check `issuer`. |
| `issuer answered access_denied` | The person refused (`login_error=denied`). |
| `issuer answered <code>`, `issuer refused: <code>` | The provider refused the request: often a callback not registered as is (`invalid_request`), a wrong secret (`invalid_client`), a wrong password or a password grant not allowed (`invalid_grant`, `unauthorized_client`). |
| `no id_token in the answer (is openid among the scopes?)` | Add `openid` to the scopes of the client at the provider. |
| `audience mismatch`, `authorized party mismatch` | The ID token was not made for `client-id`. |
| `nonce mismatch` | The ID token belongs to another login. |
| Any reason of [When a token is refused](#when-a-token-is-refused) | The ID token is checked like an OAuth2 token. |

A login that succeeds but gives too few permissions is not refused: `/whoami` shows `scopes: ["read"]` and no `roles`. The provider did not put the roles in the **ID token**: see Keycloak below.

### Keycloak login

1. In the client `local-registry`: turn on **Client authentication** and **Standard flow** (redirect), and **Direct access grants** for the self-login only.
2. **Valid redirect URIs**: the callback, such as `https://registry.corp.example/auth/oidc/keycloak/callback`. **Valid post logout redirect URIs**: the return of the logout, such as `https://registry.corp.example/auth/oidc/keycloak/logout/callback`. **Web origins**: leave empty, the browser never calls Keycloak from a script.
3. **Advanced → Proof Key for Code Exchange Code Challenge Method**: `S256`.
4. **Put the roles in the ID token.** Keycloak writes `realm_access.roles` in the access token only. **Clients → local-registry → Client scopes → local-registry-dedicated → Add mapper → By configuration → User Realm Role**: *Token Claim Name* `realm_access.roles`, *Multivalued* on, *Add to ID token* on. Without it, everybody gets the permissions open to any token.
5. Copy the secret from **Credentials**, and give it to the registry in `OIDC_CLIENT_SECRET`.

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

### Dex login

Register the callback in the static client, and read its secret from the environment of Dex with `secretEnv` rather than writing it in the file:

```yaml
# Dex configuration (extract)
staticClients:
  - id: local-registry
    name: Local Registry
    secretEnv: LOCAL_REGISTRY_CLIENT_SECRET
    redirectURIs: ["https://registry.corp.example/auth/oidc/dex/callback"]
oauth2:
  passwordConnector: local     # for the self-login only
```

```yaml
# Local Registry
        login:
          client-id: local-registry
          client-secret: ${DEX_CLIENT_SECRET}
          label: Dex
          scopes: [openid, email, profile, groups]   # without groups, Dex sends no groups
```

Dex has no `end_session_endpoint`: the logout at the provider is not offered, and the web interface only offers the logout of the registry.

### Casdoor login

In the application, add the callback to **Redirect URLs**, and tick **Authorization code** (and **Password** for the self-login). For the logout at the provider, add its return address (`…/auth/oidc/<name>/logout/callback`) to **Redirect URLs** too. The client id and secret are on the same page. After a first login, check with `/whoami` that the `roles` path reads the ID token as expected.

The `auth.oidc` section of older configurations is ignored: `local-registry config` shows `set, not read: configure the login of an issuer in auth.oauth2.issuers[].login`. `auth.type: ldap`, planned to check passwords against a directory, is not implemented yet.

## Next steps

- [Security](security.md): the overall model, protected reads, login sessions, HTTPS and CORS.
- [Audit log](audit-log.md): what each event contains, and how to search it.
- [Configuration](configuration.md): where the `auth` section fits among the other settings.

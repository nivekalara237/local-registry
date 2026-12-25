# OIDC self-login (auth.type oidc, login.self-login: true): the login form of the web interface
# sends a user name and a password, which the server checks at the issuer (password grant). The
# session cookie then reads, and writes with the anti-CSRF token of the session. run.sh starts
# this server with the issuer "fake" (e2e/tools/fakeidp) and --anonymous-read=false.

# --- /capabilities announces the login, without client id, secret nor address of the issuer.
GET {{url}}/capabilities
HTTP 200
[Asserts]
jsonpath "$.auth.session" == true
jsonpath "$.auth.oidc" count == 1
jsonpath "$.auth.oidc[0].name" == "fake"
jsonpath "$.auth.oidc[0].label" == "Fake IdP"
jsonpath "$.auth.oidc[0].redirect" == true
jsonpath "$.auth.oidc[0].selfLogin" == true
jsonpath "$.auth.oidc[0].login" == "/auth/oidc/fake/login"
body not contains "local-registry"
body not contains "{{idp_url}}"

# --- Refusals: one answer whatever the cause, and no cookie.
POST {{url}}/auth/oidc/fake/login
{"username": "alice", "password": "wrong-password"}
HTTP 401
[Asserts]
jsonpath "$.error" == "invalid user name or password"
header "Set-Cookie" not exists

POST {{url}}/auth/oidc/fake/login
[FormParams]
username: alice
password: {{oidc_alice_password}}
HTTP 415

POST {{url}}/auth/oidc/unknown/login
{"username": "alice", "password": "{{oidc_alice_password}}"}
HTTP 404

# A page of a foreign origin cannot log the browser in (login CSRF).
POST {{url}}/auth/oidc/fake/login
Origin: https://evil.example
{"username": "alice", "password": "{{oidc_alice_password}}"}
HTTP 403

# --- Login of alice: the cookie, and the caller with the anti-CSRF token.
POST {{url}}/auth/oidc/fake/login
{"username": "alice", "password": "{{oidc_alice_password}}"}
HTTP 200
[Captures]
session_id: cookie "__Host-lr_session"
csrf_token: jsonpath "$.csrfToken"
[Asserts]
header "Cache-Control" == "no-store"
header "Referrer-Policy" == "no-referrer"
cookie "__Host-lr_session[Secure]" exists
cookie "__Host-lr_session[HttpOnly]" exists
cookie "__Host-lr_session[SameSite]" == "Strict"
jsonpath "$.method" == "oidc"
jsonpath "$.subject" == "oauth2:fake:u-alice"
jsonpath "$.name" == "alice"
jsonpath "$.scopes" contains "publish"
jsonpath "$.csrfToken" matches "^[A-Za-z0-9_-]{43}$"

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 200
[Asserts]
jsonpath "$.method" == "oidc"
jsonpath "$.csrfToken" == {{csrf_token}}

GET {{url}}/products
Cookie: __Host-lr_session={{session_id}}
HTTP 200

# --- Writes with the cookie: the anti-CSRF token is required.
PUT {{url}}/demo-oidc/artifacts/v1.0.0/files/demo.txt
Cookie: __Host-lr_session={{session_id}}
```
refused
```
HTTP 403
[Asserts]
jsonpath "$.error" contains "X-CSRF-Token required"

PUT {{url}}/demo-oidc/artifacts/v1.0.0/files/demo.txt
Cookie: __Host-lr_session={{session_id}}
X-CSRF-Token: {{csrf_token}}
```
accepted
```
HTTP 201

# --- Logout: the old cookie is refused.
DELETE {{url}}/auth/session
Cookie: __Host-lr_session={{session_id}}
HTTP 204

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 401

# --- bob logs in, but may not publish: he is not in the group lr-publish.
POST {{url}}/auth/oidc/fake/login
{"username": "bob", "password": "{{oidc_bob_password}}"}
HTTP 200
[Captures]
bob_session: cookie "__Host-lr_session"
bob_csrf: jsonpath "$.csrfToken"
[Asserts]
jsonpath "$.subject" == "oauth2:fake:u-bob"
jsonpath "$.scopes" count == 1
jsonpath "$.scopes[0]" == "read"

PUT {{url}}/demo-oidc/artifacts/v1.0.0/files/bob.txt
Cookie: __Host-lr_session={{bob_session}}
X-CSRF-Token: {{bob_csrf}}
```
refused
```
HTTP 403
[Asserts]
jsonpath "$.error" == "permission publish required"

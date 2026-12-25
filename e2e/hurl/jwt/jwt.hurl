# auth.type oauth2: the JWTs of the issuer corp-sso next to the upload token. run.sh restarts the
# server with an issuer whose key it made for the run (e2e/tools/jwtsign), login sessions and
# --anonymous-read=false. The tokens are signed for the run and handed through the secrets file:
#   jwt_alice          alice, group lr-publish, valid 5 minutes
#   jwt_bob            bob, no group
#   jwt_expired        alice, expired an hour ago
#   jwt_other_audience alice, for another application
#   jwt_other_issuer   alice, signed by corp-sso but naming another iss
#   jwt_foreign_key    alice, signed by a key the server does not know

# --- GET /whoami: the caller of a JWT, named oauth2:<issuer>:<sub>.
GET {{url}}/whoami
Authorization: Bearer {{jwt_alice}}
HTTP 200
[Asserts]
header "Cache-Control" == "no-store"
jsonpath "$.method" == "oauth2"
jsonpath "$.subject" == "oauth2:corp-sso:u-alice"
jsonpath "$.name" == "alice"
jsonpath "$.email" == "alice@example.com"
jsonpath "$.roles" contains "lr-publish"
jsonpath "$.scopes" count == 2
jsonpath "$.scopes" contains "read"
jsonpath "$.scopes" contains "publish"
jsonpath "$.tokenId" not exists

# Without the group, the permissions block grants read only.
GET {{url}}/whoami
Authorization: Bearer {{jwt_bob}}
HTTP 200
[Asserts]
jsonpath "$.name" == "bob"
jsonpath "$.scopes" count == 1
jsonpath "$.scopes[0]" == "read"

# The upload token still works next to the JWTs: both are sent as Bearer.
GET {{url}}/whoami
Authorization: Bearer {{token}}
HTTP 200
[Asserts]
jsonpath "$.method" == "token"

# --- Refusals: a single Bearer challenge, and the generic message (the cause is in the audit).
GET {{url}}/whoami
Authorization: Bearer {{jwt_expired}}
HTTP 401
[Asserts]
header "WWW-Authenticate" == "Bearer"
jsonpath "$.error" not contains "expired"

GET {{url}}/whoami
Authorization: Bearer {{jwt_other_audience}}
HTTP 401

GET {{url}}/whoami
Authorization: Bearer {{jwt_other_issuer}}
HTTP 401

GET {{url}}/whoami
Authorization: Bearer {{jwt_foreign_key}}
HTTP 401

# --- Reads need credentials (anonymous-read=false): a JWT is enough.
GET {{url}}/products
HTTP 401

GET {{url}}/products
Authorization: Bearer {{jwt_alice}}
HTTP 200

# --- Permissions: bob holds read only, so a write answers 403 (the token is valid).
PUT {{url}}/demo-jwt/artifacts/v1.0.0/files/demo.txt
Authorization: Bearer {{jwt_bob}}
```
refused
```
HTTP 403
[Asserts]
jsonpath "$.error" == "permission publish required"

# --- Writes: alice uploads into the staging area of a version, never published here.
PUT {{url}}/demo-jwt/artifacts/v1.0.0/files/demo.txt
Authorization: Bearer {{jwt_alice}}
```
staged by alice
```
HTTP 201
[Asserts]
jsonpath "$.name" == "demo.txt"

PUT {{url}}/demo-jwt/artifacts/v1.0.0/files/demo.txt
Authorization: Bearer {{jwt_expired}}
```
refused
```
HTTP 401

# --- Login session with a JWT: the cookie ends with the token (5 minutes), not after 24 hours.
POST {{url}}/auth/session
Authorization: Bearer {{jwt_alice}}
HTTP 200
[Captures]
session_id: cookie "__Host-lr_session"
[Asserts]
jsonpath "$.subject" == "oauth2:corp-sso:u-alice"
cookie "__Host-lr_session[Max-Age]" <= 300
cookie "__Host-lr_session[Max-Age]" >= 240

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 200
[Asserts]
jsonpath "$.method" == "oauth2"

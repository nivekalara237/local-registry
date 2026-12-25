# auth.type basic: the users of the configuration file next to the upload token.
# run.sh starts this server with a configuration holding alice, and --anonymous-read=false
# (see auth/anonymous-read.hurl). Her password is drawn for the run: {{alice_password}}.

# --- GET /whoami: alice is a basic user, named basic:alice.
GET {{url}}/whoami
[BasicAuth]
alice: {{alice_password}}
HTTP 200
[Asserts]
header "Cache-Control" == "no-store"
jsonpath "$.method" == "basic"
jsonpath "$.name" == "alice"
jsonpath "$.subject" == "basic:alice"
jsonpath "$.scopes" count == 2
jsonpath "$.scopes" contains "publish"
jsonpath "$.tokenId" not exists

# The upload token still works next to the users.
GET {{url}}/whoami
Authorization: Bearer {{token}}
HTTP 200
[Asserts]
jsonpath "$.method" == "token"
jsonpath "$.scopes" count == 4

# --- Refusals: one challenge per method, Basic then Bearer.
GET {{url}}/whoami
[BasicAuth]
alice: wrong-password
HTTP 401
[Asserts]
header "WWW-Authenticate" count == 2
header "WWW-Authenticate" nth 0 startsWith "Basic realm="
header "WWW-Authenticate" nth 1 == "Bearer"
jsonpath "$.error" contains "send Basic or Bearer"

GET {{url}}/whoami
[BasicAuth]
mallory: {{alice_password}}
HTTP 401

# --- Writes: alice uploads into the staging area of a version, never published here.
PUT {{url}}/demo-basic/artifacts/v1.0.0/files/demo.txt
[BasicAuth]
alice: {{alice_password}}
```
staged by alice
```
HTTP 201
[Asserts]
jsonpath "$.name" == "demo.txt"

PUT {{url}}/demo-basic/artifacts/v1.0.0/files/demo.txt
[BasicAuth]
alice: wrong-password
```
refused
```
HTTP 401

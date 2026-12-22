# --anonymous-read=false: every read needs credentials, a basic user or the upload token.
# run.sh starts this server on the data seeded by seed/: gitlab v0.1.0 is published.

# --- Refused without credentials: 401 with the challenges.
GET {{url}}/products
HTTP 401
[Asserts]
header "WWW-Authenticate" count == 2
jsonpath "$.error" contains "send Basic or Bearer"

GET {{url}}/gitlab/artifacts/latest
HTTP 401

GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
HTTP 401

GET {{url}}/products
[BasicAuth]
alice: wrong-password
HTTP 401

# --- Accepted with a basic user or the upload token.
GET {{url}}/products
[BasicAuth]
alice: {{alice_password}}
HTTP 200
[Asserts]
jsonpath "$[*].product" contains "gitlab"

GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
[BasicAuth]
alice: {{alice_password}}
HTTP 200
[Asserts]
sha256 == hex,5e3c935149d6200dc6a2796e4839e9b6c0a4fd05368b83be59ba4e461edd7683;

GET {{url}}/gitlab/artifacts/latest
Authorization: Bearer {{token}}
HTTP 200
[Asserts]
jsonpath "$[0].path" contains "/gitlab/artifacts/v0.1.0/files/"

# --- Public paths: probes, capabilities and the schema answer without credentials.
GET {{url}}/healthz
HTTP 200

GET {{url}}/livez
HTTP 200

GET {{url}}/capabilities
HTTP 200

GET {{url}}/registry/json-schema
HTTP 200

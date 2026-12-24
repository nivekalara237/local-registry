# GET /whoami
# The caller the server authenticated, never a secret. Always needs credentials, even when
# reads are anonymous. Basic users are covered by auth/basic.hurl.

# The upload token: method token, named by its token_id (12 hex digits).
GET {{url}}/whoami
Authorization: Bearer {{token}}
HTTP 200
[Captures]
token_id: jsonpath "$.tokenId"
[Asserts]
header "Content-Type" == "application/json"
header "Cache-Control" == "no-store"
jsonpath "$.method" == "token"
jsonpath "$.name" == "upload-token"
jsonpath "$.tokenId" matches /^[0-9a-f]{12}$/
jsonpath "$.subject" == "token:{{token_id}}"

# No credentials: 401 with the challenge, even though reads are anonymous here.
GET {{url}}/whoami
HTTP 401
[Asserts]
header "WWW-Authenticate" == "Bearer"
jsonpath "$.error" == "invalid or missing bearer token"

GET {{url}}/whoami
Authorization: Bearer wrong-token
HTTP 401

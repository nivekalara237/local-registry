# GET /releases/search?publishedBy=
# The versions published by one caller, newest first, read from the index.json of each product.

# The seed publishes with the upload token: its token_id is the publishedBy of its versions.
GET {{url}}/gitlab/releases/v0.1.0
HTTP 200
[Captures]
token_id: jsonpath "$.publishedBy"

GET {{url}}/releases/search
[Query]
publishedBy: {{token_id}}
HTTP 200
[Asserts]
header "Content-Type" == "application/json"
jsonpath "$.apiVersion" == "local-registry/v1"
jsonpath "$.limit" == 25
jsonpath "$.total" >= 2
jsonpath "$.next" == null
jsonpath "$.items[0].publishedBy" == "{{token_id}}"
jsonpath "$.items[0].publishedAt" isIsoDate
jsonpath "$.items[0].product" isString
jsonpath "$.items[0].displayName" isString
jsonpath "$.items[0].version" isString
jsonpath "$.items[0].prerelease" isBoolean
jsonpath "$.items[0].deprecated" exists
jsonpath "$.items[*].version" contains "v0.1.0"

# One item per page: a next cursor, also in the Link header.
GET {{url}}/releases/search
[Query]
publishedBy: {{token_id}}
limit: 1
HTTP 200
[Captures]
next: jsonpath "$.next"
[Asserts]
jsonpath "$.items" count == 1
jsonpath "$.next" isString
header "Link" contains "rel=\"next\""

GET {{url}}/releases/search
[Query]
publishedBy: {{token_id}}
limit: 1
cursor: {{next}}
HTTP 200
[Asserts]
jsonpath "$.items" count == 1

# The exact value only: nobody published as basic:nobody.
GET {{url}}/releases/search?publishedBy=basic:nobody
HTTP 200
[Asserts]
jsonpath "$.total" == 0
jsonpath "$.items" count == 0

# publishedBy is required.
GET {{url}}/releases/search
HTTP 400
[Asserts]
jsonpath "$.error" contains "publishedBy is required"

# Unknown parameter, invalid sort or limit.
GET {{url}}/releases/search?publishedBy=x&product=gitlab
HTTP 400
[Asserts]
jsonpath "$.error" contains "unknown parameter"

GET {{url}}/releases/search?publishedBy=x&sort=version&limit=0
HTTP 400
[Asserts]
jsonpath "$.error" contains "sort must be publishedAt or -publishedAt"
jsonpath "$.error" contains "limit must be between 1 and 100"

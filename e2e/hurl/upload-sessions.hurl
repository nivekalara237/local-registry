# Upload sessions: a large file sent in parts, in any order, resumable, then completed.
#   GET    /capabilities
#   POST   /{product}/artifacts/{version}/uploads                open a session
#   PUT    /{product}/artifacts/{version}/uploads/{id}/parts/{n} send part n
#   GET    /{product}/artifacts/{version}/uploads/{id}           parts received so far
#   POST   /{product}/artifacts/{version}/uploads/{id}/complete  check the file and stage it
#   DELETE /{product}/artifacts/{version}/uploads/{id}           abandon the session
# run.sh generates fixtures/.generated/model.bin (2.5 parts) and its parts, and passes their
# sizes and sha256 as variables. Product demo-sessions is used by this scenario only.

# --- What the server supports: no token needed.
GET {{url}}/capabilities
HTTP 200
[Asserts]
jsonpath "$.uploads.sessions" == true
jsonpath "$.uploads.part_size" == {{part_size}}
jsonpath "$.uploads.max_parts" == 10000
jsonpath "$.downloads.ranges" == true

# --- Opening a session needs the token, and refuses the files sent with PUT.
POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads
{"name": "model.bin", "size": {{model_size}}}
HTTP 401

POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads
Authorization: Bearer {{token}}
{"name": "registry.yaml", "size": 100}
HTTP 422
[Asserts]
jsonpath "$.error" contains "is sent with PUT"

POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads
Authorization: Bearer {{token}}
{"name": "model.bin", "size": {{model_size}}}
HTTP 201
[Captures]
upload_id: jsonpath "$.upload_id"
[Asserts]
jsonpath "$.name" == "model.bin"
jsonpath "$.size" == {{model_size}}
jsonpath "$.part_size" == {{part_size}}
jsonpath "$.parts_count" == 3
jsonpath "$.expires_at" exists

# --- Parts, in any order: the last one first.
PUT {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/parts/3
Authorization: Bearer {{token}}
X-Checksum-Sha256: {{part3_sha}}
file,fixtures/.generated/part-3;
HTTP 200
[Asserts]
jsonpath "$.number" == 3
jsonpath "$.size" == {{last_part_size}}
jsonpath "$.sha256" == "{{part3_sha}}"

# A part whose content does not match its checksum is refused.
PUT {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/parts/1
Authorization: Bearer {{token}}
X-Checksum-Sha256: {{part2_sha}}
file,fixtures/.generated/part-1;
HTTP 422
[Asserts]
jsonpath "$.error" contains "sha256 mismatch for part 1"

# A part of the wrong size is refused.
PUT {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/parts/1
Authorization: Bearer {{token}}
X-Checksum-Sha256: {{part3_sha}}
file,fixtures/.generated/part-3;
HTTP 400

# --- After a cut, the client asks what was received: part 3 only.
GET {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}
Authorization: Bearer {{token}}
HTTP 200
[Asserts]
jsonpath "$.parts" count == 1
jsonpath "$.parts[0].number" == 3

# Completing now lists the missing parts.
POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/complete
Authorization: Bearer {{token}}
{"sha256": "{{model_sha}}"}
HTTP 422
[Asserts]
jsonpath "$.error" == "missing parts: 1, 2"

PUT {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/parts/1
Authorization: Bearer {{token}}
X-Checksum-Sha256: {{part1_sha}}
file,fixtures/.generated/part-1;
HTTP 200

PUT {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/parts/2
Authorization: Bearer {{token}}
X-Checksum-Sha256: {{part2_sha}}
file,fixtures/.generated/part-2;
HTTP 200

# --- Completion checks the whole file: a wrong sha256 keeps the session.
POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/complete
Authorization: Bearer {{token}}
{"sha256": "{{part1_sha}}"}
HTTP 422
[Asserts]
jsonpath "$.error" contains "sha256 mismatch"

POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}/complete
Authorization: Bearer {{token}}
{"sha256": "{{model_sha}}"}
HTTP 201
[Asserts]
jsonpath "$.name" == "model.bin"
jsonpath "$.size" == {{model_size}}
jsonpath "$.sha256" == "{{model_sha}}"

# The session is gone: the file is staged, as after PUT …/files/model.bin.
GET {{url}}/demo-sessions/artifacts/v1.0.0/uploads/{{upload_id}}
Authorization: Bearer {{token}}
HTTP 404

# --- Then the version is published as usual.
PUT {{url}}/demo-sessions/artifacts/v1.0.0/files/registry.yaml
Authorization: Bearer {{token}}
X-Checksum-Sha256: ECEFEE6EA38F8BE32378808D0D88C28F7E97C81B1AF88252CE61975D5046CCA7
file,fixtures/gitlab/v0.1.0/registry.yaml;
HTTP 201

POST {{url}}/demo-sessions/artifacts/v1.0.0/publish
Authorization: Bearer {{token}}
HTTP 200

GET {{url}}/demo-sessions/artifacts/v1.0.0/files/model.bin
HTTP 200
[Asserts]
bytes count == {{model_size}}
sha256 toHex == "{{model_sha}}"

# Downloads by ranges, as the client does in parallel.
GET {{url}}/demo-sessions/artifacts/v1.0.0/files/model.bin
Range: bytes=0-9
HTTP 206
[Asserts]
header "Content-Range" == "bytes 0-9/{{model_size}}"
body == "local-regi"

# A published version takes no new session.
POST {{url}}/demo-sessions/artifacts/v1.0.0/uploads
Authorization: Bearer {{token}}
{"name": "late.bin", "size": 10}
HTTP 409

# --- Abandon a session.
POST {{url}}/demo-sessions/artifacts/v2.0.0/uploads
Authorization: Bearer {{token}}
{"name": "model.bin", "size": {{model_size}}}
HTTP 201
[Captures]
abandoned_id: jsonpath "$.upload_id"

DELETE {{url}}/demo-sessions/artifacts/v2.0.0/uploads/{{abandoned_id}}
Authorization: Bearer {{token}}
HTTP 204

GET {{url}}/demo-sessions/artifacts/v2.0.0/uploads/{{abandoned_id}}
Authorization: Bearer {{token}}
HTTP 404

# A session belongs to its version.
GET {{url}}/demo-sessions/artifacts/v9.9.9/uploads/{{upload_id}}
Authorization: Bearer {{token}}
HTTP 404

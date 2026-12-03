# GET /{product}/artifacts/{version}/files/{name} with storage-downloads: redirect (bucket only).
# Run with: LOCAL_REGISTRY_STORAGE_TYPE=s3 … LOCAL_REGISTRY_STORAGE_DOWNLOADS=redirect \
#   e2e/hurl/run.sh redirect/download-redirect.hurl
# The server answers 302 to a signed URL of the bucket; HEAD, 304 and 404 are answered by it.

GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
HTTP 302
[Asserts]
header "Location" contains "X-Amz-Signature="
header "Location" contains "response-content-disposition="
header "Cache-Control" == "no-store"

# Following the redirect downloads the file from the bucket.
GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
[Options]
location: true
HTTP 200
[Asserts]
sha256 == hex,5e3c935149d6200dc6a2796e4839e9b6c0a4fd05368b83be59ba4e461edd7683;

# Resume a download: Range follows the redirect.
GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
Range: bytes=7-
[Options]
location: true
HTTP 206
[Asserts]
body == "linux amd64 v0.1.0\n"

# HEAD is answered by the server: a URL signed for GET does not take a HEAD.
HEAD {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
HTTP 200
[Captures]
last_modified: header "Last-Modified"
[Asserts]
header "Content-Length" == "26"
header "Content-Disposition" == "attachment; filename=gitlab_0.1.0_linux_amd64.tar.gz"
header "Location" not exists

# A conditional download the file matches: 304, no redirect.
GET {{url}}/gitlab/artifacts/v0.1.0/files/gitlab_0.1.0_linux_amd64.tar.gz
If-Modified-Since: {{last_modified}}
HTTP 304

# A missing file answers 404 here, not an error page of the bucket.
GET {{url}}/gitlab/artifacts/v0.1.0/files/missing.tar.gz
HTTP 404

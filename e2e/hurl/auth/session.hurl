# Login sessions (auth.session.enable): a browser logs in once on POST /auth/session, then reads
# with the cookie. The cookie never authenticates a write. run.sh starts this server with
# --anonymous-read=false, on the loopback, where plain http is accepted.

GET {{url}}/capabilities
HTTP 200
[Asserts]
jsonpath "$.auth.session" == true
jsonpath "$.auth.schemes" count == 2

# --- Login: a new cookie, and the caller, as /whoami.
POST {{url}}/auth/session
[BasicAuth]
alice: {{alice_password}}
HTTP 200
[Captures]
session_id: cookie "__Host-lr_session"
[Asserts]
header "Cache-Control" == "no-store"
cookie "__Host-lr_session[Secure]" exists
cookie "__Host-lr_session[HttpOnly]" exists
cookie "__Host-lr_session[SameSite]" == "Strict"
cookie "__Host-lr_session[Path]" == "/"
jsonpath "$.subject" == "basic:alice"

# --- Reads with the cookie only.
GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 200
[Asserts]
jsonpath "$.name" == "alice"

GET {{url}}/products
Cookie: __Host-lr_session={{session_id}}
HTTP 200

# A write with the cookie only is refused: it needs the Authorization header.
PUT {{url}}/demo-session/artifacts/v1.0.0/files/demo.txt
Cookie: __Host-lr_session={{session_id}}
```
refused
```
HTTP 401

# --- Refusals: wrong password, and the web interface gets the Session challenge only.
POST {{url}}/auth/session
X-Requested-With: localreui
[BasicAuth]
alice: wrong-password
HTTP 401
[Asserts]
header "WWW-Authenticate" == "Session"
header "Set-Cookie" not exists

# --- Logout: 204, the cookie cleared, the old cookie refused.
DELETE {{url}}/auth/session
Cookie: __Host-lr_session={{session_id}}
HTTP 204
[Asserts]
header "Set-Cookie" contains "Max-Age=0"

GET {{url}}/products
Cookie: __Host-lr_session={{session_id}}
HTTP 401

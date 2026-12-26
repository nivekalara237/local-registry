# OIDC redirect login (auth.type oidc): the browser goes to the login page of the issuer and comes
# back with a code, which the server trades for an ID token (Authorization Code with PKCE). The
# login page of e2e/tools/fakeidp logs the user of login_hint in at once (alice by default).
# hurl keeps the cookies between the requests, as a browser: the state cookie goes back with the
# callback. run.sh sets ui.public-url http://localhost:3000 and ui.base-path /ui.

# --- Start: the state cookie, and the login page of the issuer.
GET {{url}}/auth/oidc/fake/login?return_to=/products
HTTP 302
[Captures]
authorize_url: header "Location"
[Asserts]
header "Location" startsWith "{{idp_url}}/authorize?"
header "Location" contains "code_challenge_method=S256"
header "Location" contains "redirect_uri=http%3A%2F%2F127.0.0.1"
header "Cache-Control" == "no-store"
header "Referrer-Policy" == "no-referrer"
cookie "__Host-lr_oidc[Secure]" exists
cookie "__Host-lr_oidc[HttpOnly]" exists
cookie "__Host-lr_oidc[SameSite]" == "Lax"
cookie "__Host-lr_oidc[Max-Age]" == 300

# The login page logs alice in, and sends the browser back to the callback.
GET {{authorize_url}}
HTTP 302
[Captures]
callback_url: header "Location"
[Asserts]
header "Location" startsWith "{{url}}/auth/oidc/fake/callback?"
header "Location" contains "code="

# --- Callback: the session opens, the browser goes back to the web interface.
GET {{callback_url}}
HTTP 303
[Captures]
session_id: cookie "__Host-lr_session"
[Asserts]
header "Location" == "http://localhost:3000/ui/products"
header "Referrer-Policy" == "no-referrer"
cookie "__Host-lr_session[SameSite]" == "Strict"
cookie "__Host-lr_oidc[Max-Age]" == 0

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 200
[Asserts]
jsonpath "$.method" == "oidc"
jsonpath "$.subject" == "oauth2:fake:u-alice"
jsonpath "$.csrfToken" exists

# The callback serves once.
GET {{callback_url}}
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/?login_error=expired"
cookie "__Host-lr_session" not exists

# --- The person refuses at the issuer: back to the interface, with login_error=denied.
GET {{url}}/auth/oidc/fake/login?return_to=/products
HTTP 302
[Captures]
authorize_url: header "Location"

GET {{authorize_url}}&login_hint=deny
HTTP 302
[Captures]
callback_url: header "Location"
[Asserts]
header "Location" contains "error=access_denied"

GET {{callback_url}}
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/products?login_error=denied"
cookie "__Host-lr_session" not exists

# --- Refused before the issuer: a return_to of another site, an unknown issuer.
GET {{url}}/auth/oidc/fake/login?return_to=https://evil.example.com
HTTP 400

GET {{url}}/auth/oidc/unknown/login
HTTP 404

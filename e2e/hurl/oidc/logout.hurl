# Logout at the issuer (OpenID Connect RP-Initiated Logout 1.0). The web interface submits a
# form with the csrfToken of the session; the session ends, and the browser posts the ID token
# to the end_session_endpoint of the issuer (id_token_hint), which sends it back to the logout
# callback with the state. Hurl plays the browser: it submits the form of the logout page itself.
# run.sh registers http://127.0.0.1:<port>/auth/oidc/fake/logout/callback at e2e/tools/fakeidp.

# --- /capabilities announces the logout: the issuer has an end_session_endpoint.
GET {{url}}/capabilities
HTTP 200
[Asserts]
jsonpath "$.auth.oidc[0].logout" == "/auth/oidc/fake/logout"

# --- Login of alice.
POST {{url}}/auth/oidc/fake/login
{"username": "alice", "password": "{{oidc_alice_password}}"}
HTTP 200
[Captures]
session_id: cookie "__Host-lr_session"
csrf_token: jsonpath "$.csrfToken"

# --- Refusals: the session stays, the browser goes back to the interface with logout_error.
POST {{url}}/auth/oidc/fake/logout
Cookie: __Host-lr_session={{session_id}}
[FormParams]
csrf_token: forged
return_to: /products
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/products?logout_error=failed"

POST {{url}}/auth/oidc/fake/logout
Cookie: __Host-lr_session={{session_id}}
[FormParams]
return_to: /products
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/products?logout_error=failed"

# A page of a foreign origin cannot send the browser to the logout.
POST {{url}}/auth/oidc/fake/logout
Origin: https://evil.example
Cookie: __Host-lr_session={{session_id}}
[FormParams]
csrf_token: {{csrf_token}}
HTTP 403

POST {{url}}/auth/oidc/fake/logout
Cookie: __Host-lr_session={{session_id}}
[FormParams]
csrf_token: {{csrf_token}}
return_to: https://evil.example.com
HTTP 400

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 200

# --- Logout: the session ends, and the page posts the ID token to the issuer.
POST {{url}}/auth/oidc/fake/logout
Cookie: __Host-lr_session={{session_id}}
[FormParams]
csrf_token: {{csrf_token}}
return_to: /products
HTTP 200
[Captures]
id_token_hint: xpath "string(//input[@name='id_token_hint']/@value)"
logout_state: xpath "string(//input[@name='state']/@value)"
[Asserts]
header "Content-Type" startsWith "text/html"
header "Cache-Control" == "no-store"
header "Content-Security-Policy" contains "script-src 'sha256-"
header "Content-Security-Policy" contains "form-action {{idp_url}}"
xpath "string(//form/@action)" == "{{idp_url}}/logout"
xpath "string(//input[@name='client_id']/@value)" == "local-registry"
xpath "string(//input[@name='post_logout_redirect_uri']/@value)" == "{{url}}/auth/oidc/fake/logout/callback"
xpath "string(//input[@name='id_token_hint']/@value)" matches "^[^.]+\\.[^.]+\\.[^.]+$"
cookie "__Host-lr_session[Max-Age]" == 0

GET {{url}}/whoami
Cookie: __Host-lr_session={{session_id}}
HTTP 401

# The browser submits the form: the issuer logs alice out, and sends it back with the state.
POST {{idp_url}}/logout
[FormParams]
id_token_hint: {{id_token_hint}}
client_id: local-registry
post_logout_redirect_uri: {{url}}/auth/oidc/fake/logout/callback
state: {{logout_state}}
HTTP 302
[Captures]
logout_callback: header "Location"
[Asserts]
header "Location" startsWith "{{url}}/auth/oidc/fake/logout/callback?state="

GET {{logout_callback}}
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/products?logout=done"
header "Referrer-Policy" == "no-referrer"

# The state serves once: back to the root of the interface.
GET {{logout_callback}}
HTTP 303
[Asserts]
header "Location" == "http://localhost:3000/ui/?logout=done"

# --- Without a session: the same page, without id_token_hint (never a redirect: the CSP of
# the web interface would block it); the issuer asks to confirm.
POST {{url}}/auth/oidc/fake/logout
[FormParams]
return_to: /
HTTP 200
[Captures]
confirm_state: xpath "string(//input[@name='state']/@value)"
[Asserts]
header "Location" not exists
xpath "string(//form/@action)" == "{{idp_url}}/logout"
xpath "string(//input[@name='client_id']/@value)" == "local-registry"
xpath "//input[@name='id_token_hint']" count == 0

POST {{idp_url}}/logout
[FormParams]
client_id: local-registry
post_logout_redirect_uri: {{url}}/auth/oidc/fake/logout/callback
state: {{confirm_state}}
HTTP 200
[Asserts]
body contains "Do you want to log out"

# --- The issuer refuses a post_logout_redirect_uri that is not registered.
POST {{idp_url}}/logout
[FormParams]
id_token_hint: {{id_token_hint}}
client_id: local-registry
post_logout_redirect_uri: https://evil.example.com/
HTTP 400

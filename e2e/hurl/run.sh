#!/usr/bin/env bash
# Runs the Hurl scenarios of the HTTP API against a fresh local-registry.
#
#   e2e/hurl/run.sh                     build, start a server on an empty asset path, run every scenario
#   e2e/hurl/run.sh products.hurl       run only these scenarios (seed/ always runs first)
#   e2e/hurl/run.sh auth/basic.hurl     run only these auth scenarios (see below)
#   e2e/hurl/run.sh jwt/jwt.hurl        run only these jwt scenarios (see below)
#   e2e/hurl/run.sh oidc/redirect.hurl  run only these oidc scenarios (see below)
#   URL=https://registry.example.com e2e/hurl/run.sh products.hurl
#                                       run against a running server: no build, no seed, no auth/
#
# The scenarios of auth/ need another configuration: once the others have run, the server is
# restarted on the same data with a configuration file holding the basic user alice, login
# sessions (auth.session.enable), and --anonymous-read=false.
#
# The scenarios of jwt/ run last, on a server restarted with auth.type oauth2: one issuer whose
# ES256 key e2e/tools/jwtsign makes for the run, login sessions and --anonymous-read=false.
# The tokens are signed by the same tool, before the scenarios run.
#
# The scenarios of oidc/ run after them, on a server restarted with auth.type oidc: one issuer,
# played by e2e/tools/fakeidp on IDP_PORT (default 18095), with the redirect login and the
# self-login, the logout at the issuer, login sessions, --anonymous-read=false, and
# ui.public-url http://localhost:3000/ui where the redirect login and the logout bring the
# browser back.
#
# Environment:
#   PORT          port of the local server (default 18090)
#   IDP_PORT      port of the fake identity provider of the oidc scenarios (default 18095)
#   HURL_REPORT   directory for the HTML and JUnit reports (default: none)
#   HURL_OPTS     extra hurl options, such as --very-verbose
#
# The upload token, the passwords, the client secret and the JWTs are drawn for the run and handed to hurl
# through a secrets file: they never appear on a command line nor in the reports.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
port=${PORT:-18090}
idpPort=${IDP_PORT:-18095}
work=$(mktemp -d)
pid=
idpPid=
# generated holds the file of upload-sessions.hurl and its parts, made for the run: --file-root
# only lets hurl read under $here.
generated="$here/fixtures/.generated"

cleanup() {
  for running in "$pid" "$idpPid"; do
    if [ -n "$running" ]; then
      kill "$running" 2>/dev/null || true
      wait "$running" 2>/dev/null || true
    fi
  done
  rm -rf "$work" "$generated"
}
trap cleanup EXIT

command -v hurl >/dev/null || { echo "hurl is not installed: https://hurl.dev/docs/installation.html" >&2; exit 1; }

cd "$here"
scenarios=()
authScenarios=()
jwtScenarios=()
oidcScenarios=()
if [ "$#" -gt 0 ]; then
  for scenario in "$@"; do
    case $scenario in
      auth/*) authScenarios+=("$scenario") ;;
      jwt/*) jwtScenarios+=("$scenario") ;;
      oidc/*) oidcScenarios+=("$scenario") ;;
      *) scenarios+=("$scenario") ;;
    esac
  done
else
  scenarios=(*.hurl)
  authScenarios=(auth/*.hurl)
  jwtScenarios=(jwt/*.hurl)
  oidcScenarios=(oidc/*.hurl)
fi

report=()
if [ -n "${HURL_REPORT:-}" ]; then
  mkdir -p "$HURL_REPORT"
  report=(--report-html "$HURL_REPORT/html" --report-junit "$HURL_REPORT/junit.xml")
fi

# checkFixtures fails when a fixture no longer has the sha256 its X-Checksum-Sha256 header expects,
# typically after an editor reformatted it: the server would only answer 422.
checkFixtures() {
  local hurl line want file got bad=0
  for hurl in *.hurl seed/*.hurl auth/*.hurl jwt/*.hurl oidc/*.hurl; do
    want=
    while IFS= read -r line; do
      case $line in
        "X-Checksum-Sha256: {{"*) want= ;; # a variable: the file is generated for the run
        "X-Checksum-Sha256: "*) want=$(printf '%s' "${line#X-Checksum-Sha256: }" | tr 'A-F' 'a-f') ;;
        file,*\;)
          file=${line#file,}
          file=${file%;}
          if [ -n "$want" ]; then
            got=$(shasum -a 256 "$file" 2>/dev/null | cut -d' ' -f1)
            if [ "$got" != "$want" ]; then
              echo "$hurl: $file has sha256 ${got:-<missing file>}, X-Checksum-Sha256 says $want" >&2
              bad=1
            fi
          fi
          want=
          ;;
        "") want= ;;
      esac
    done <"$hurl"
  done
  if [ "$bad" -ne 0 ]; then
    echo "a fixture changed (reformatted by an editor?): restore it or update its X-Checksum-Sha256" >&2
    return 1
  fi
}
checkFixtures

secrets="$work/secrets"
(umask 077 && : >"$secrets")

if [ -n "${URL:-}" ]; then
  url=$URL
  if [ -n "${LOCAL_REGISTRY_UPLOAD_TOKEN:-}" ]; then
    printf 'token=%s\n' "$LOCAL_REGISTRY_UPLOAD_TOKEN" >>"$secrets"
  else
    printf 'token=none\n' >>"$secrets"
  fi
else
  url="http://127.0.0.1:$port"
  if curl -fsS -o /dev/null "$url/healthz" 2>/dev/null; then
    echo "port $port is already in use: set PORT" >&2
    exit 1
  fi
  echo "building local-registry"
  (cd "$repo" && go build -o "$work/local-registry" ./cmd)
  token=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  printf 'token=%s\n' "$token" >>"$secrets"
  mkdir -p "$work/data"

  # startServer starts local-registry on $work/data with the extra options given, and waits
  # until it answers.
  startServer() {
    LOCAL_REGISTRY_UPLOAD_TOKEN=$token "$work/local-registry" serve \
      --asset-path "$work/data" --address 127.0.0.1 --port "$port" \
      --public-url "$url" --upload-part-mb 1 "$@" >"$work/server.log" 2>&1 &
    pid=$!
    for _ in $(seq 50); do
      curl -fsS -o /dev/null "$url/healthz" 2>/dev/null && return 0
      kill -0 "$pid" 2>/dev/null || { cat "$work/server.log" >&2; exit 1; }
      sleep 0.1
    done
  }

  # stopServer stops the server started by startServer.
  stopServer() {
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
    pid=
  }

  startServer
  echo "seeding $url"
  hurl --test --jobs 1 --file-root "$here" --secrets-file "$secrets" --variable "url=$url" ${HURL_OPTS:-} seed/*.hurl
fi

# upload-sessions.hurl sends a file of two parts and a half, in the part size the server
# announces. The file is generated, cut in parts, and their sha256 handed to hurl as variables.
sessionVars=()
partSize=$(curl -fsS "$url/capabilities" 2>/dev/null | sed -n 's/.*"part_size":\([0-9]*\).*/\1/p' || true)
if [ -n "$partSize" ]; then
  rm -rf "$generated" && mkdir -p "$generated"
  modelSize=$((partSize * 2 + partSize / 2))
  yes 'local-registry upload session' | head -c "$modelSize" >"$generated/model.bin" || true
  for n in 1 2 3; do
    dd if="$generated/model.bin" of="$generated/part-$n" bs="$partSize" skip=$((n - 1)) count=1 2>/dev/null
    sessionVars+=(--variable "part${n}_sha=$(shasum -a 256 "$generated/part-$n" | cut -d' ' -f1)")
  done
  sessionVars+=(--variable "part_size=$partSize" --variable "model_size=$modelSize"
    --variable "last_part_size=$((modelSize - 2 * partSize))"
    --variable "model_sha=$(shasum -a 256 "$generated/model.bin" | cut -d' ' -f1)")
fi

# printServerLog prints the log of the local server after a failure.
printServerLog() {
  if [ -n "$pid" ]; then
    echo "--- server log" >&2
    cat "$work/server.log" >&2
  fi
}

status=0
if [ "${#scenarios[@]}" -gt 0 ]; then
  hurl --test --file-root "$here" --secrets-file "$secrets" --variable "url=$url" ${sessionVars[@]+"${sessionVars[@]}"} ${report[@]+"${report[@]}"} ${HURL_OPTS:-} "${scenarios[@]}" || status=$?
  [ "$status" -eq 0 ] || printServerLog
fi

if [ "${#authScenarios[@]}" -gt 0 ] && [ "$status" -eq 0 ]; then
  if [ -n "${URL:-}" ]; then
    echo "skipping ${authScenarios[*]}: they need a server started by this script" >&2
  else
    # The server restarts with the basic user alice, login sessions and protected reads. Her password is stored
    # in base64, as auth.basic.users expects it.
    alicePassword=$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')
    printf 'alice_password=%s\n' "$alicePassword" >>"$secrets"
    (umask 077 && cat >"$work/config.yaml" <<YAML
auth:
  type: basic
  basic:
    users:
      - username: alice
        password: $(printf '%s' "$alicePassword" | base64)
        scopes: [read, publish]
  session:
    enable: true
YAML
    )
    unset alicePassword
    stopServer
    startServer --config "$work/config.yaml" --anonymous-read=false
    authReport=()
    if [ -n "${HURL_REPORT:-}" ]; then
      authReport=(--report-html "$HURL_REPORT/html-auth" --report-junit "$HURL_REPORT/junit-auth.xml")
    fi
    hurl --test --file-root "$here" --secrets-file "$secrets" --variable "url=$url" ${authReport[@]+"${authReport[@]}"} ${HURL_OPTS:-} "${authScenarios[@]}" || status=$?
    [ "$status" -eq 0 ] || printServerLog
  fi
fi

if [ "${#jwtScenarios[@]}" -gt 0 ] && [ "$status" -eq 0 ]; then
  if [ -n "${URL:-}" ]; then
    echo "skipping ${jwtScenarios[*]}: they need a server started by this script" >&2
  else
    # jwtsign plays the identity provider: the key of the issuer, and a key it does not trust.
    (cd "$repo" && go build -o "$work/jwtsign" ./e2e/tools/jwtsign)
    mkdir -p "$work/issuer" "$work/foreign"
    "$work/jwtsign" keygen "$work/issuer"
    "$work/jwtsign" keygen "$work/foreign"
    issuer=https://sso.e2e.example.com/realms/main

    # claimsOf prints the claims of a token: claimsOf <iss> <aud> <sub> <name> <groups as JSON>.
    claimsOf() {
      printf '{"iss":"%s","aud":"%s","sub":"%s","preferred_username":"%s","email":"%s@example.com","groups":%s}' \
        "$1" "$2" "$3" "$4" "$4" "$5"
    }
    # signWith prints a JWT: signWith <key dir> <ttl> <claims>.
    signWith() { "$work/jwtsign" sign -key "$work/$1/issuer-key.pem" -ttl "$2" "$3"; }
    alice=$(claimsOf "$issuer" local-registry u-alice alice '["lr-publish"]')
    {
      printf 'jwt_alice=%s\n' "$(signWith issuer 5m "$alice")"
      printf 'jwt_bob=%s\n' "$(signWith issuer 5m "$(claimsOf "$issuer" local-registry u-bob bob '[]')")"
      printf 'jwt_expired=%s\n' "$(signWith issuer -1h "$alice")"
      printf 'jwt_other_audience=%s\n' "$(signWith issuer 5m "$(claimsOf "$issuer" other-app u-alice alice '["lr-publish"]')")"
      printf 'jwt_other_issuer=%s\n' "$(signWith issuer 5m "$(claimsOf https://evil.example.com local-registry u-alice alice '["lr-publish"]')")"
      printf 'jwt_foreign_key=%s\n' "$(signWith foreign 5m "$alice")"
    } >>"$secrets"
    (umask 077 && cat >"$work/config-jwt.yaml" <<YAML
auth:
  type: oauth2
  oauth2:
    issuers:
      - name: corp-sso
        issuer: $issuer
        audience: [local-registry]
        public-key-file: $work/issuer/issuer.pem
        claims: {name: preferred_username, email: email, roles: groups}
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publish]}
  session:
    enable: true
YAML
    )
    stopServer
    startServer --config "$work/config-jwt.yaml" --anonymous-read=false
    jwtReport=()
    if [ -n "${HURL_REPORT:-}" ]; then
      jwtReport=(--report-html "$HURL_REPORT/html-jwt" --report-junit "$HURL_REPORT/junit-jwt.xml")
    fi
    hurl --test --file-root "$here" --secrets-file "$secrets" --variable "url=$url" ${jwtReport[@]+"${jwtReport[@]}"} ${HURL_OPTS:-} "${jwtScenarios[@]}" || status=$?
    [ "$status" -eq 0 ] || printServerLog
  fi
fi

if [ "${#oidcScenarios[@]}" -gt 0 ] && [ "$status" -eq 0 ]; then
  if [ -n "${URL:-}" ]; then
    echo "skipping ${oidcScenarios[*]}: they need a server started by this script" >&2
  else
    idpURL="http://127.0.0.1:$idpPort"
    if curl -fsS -o /dev/null "$idpURL/healthz" 2>/dev/null; then
      echo "port $idpPort is already in use: set IDP_PORT" >&2
      exit 1
    fi
    # fakeidp plays the identity provider: the client secret and the passwords of alice and bob
    # reach it, and the server, through the environment only.
    (cd "$repo" && go build -o "$work/fakeidp" ./e2e/tools/fakeidp)
    clientSecret=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
    oidcAlice=$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')
    oidcBob=$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')
    printf 'oidc_alice_password=%s\noidc_bob_password=%s\n' "$oidcAlice" "$oidcBob" >>"$secrets"
    FAKEIDP_CLIENT_SECRET=$clientSecret FAKEIDP_PASSWORDS="alice=$oidcAlice,bob=$oidcBob" \
      "$work/fakeidp" -addr "127.0.0.1:$idpPort" \
      -post-logout-redirect-uri "$url/auth/oidc/fake/logout/callback" >"$work/fakeidp.log" 2>&1 &
    idpPid=$!
    unset oidcAlice oidcBob
    for _ in $(seq 50); do
      curl -fsS -o /dev/null "$idpURL/healthz" 2>/dev/null && break
      kill -0 "$idpPid" 2>/dev/null || { cat "$work/fakeidp.log" >&2; exit 1; }
      sleep 0.1
    done
    (umask 077 && cat >"$work/config-oidc.yaml" <<YAML
ui:
  public-url: http://localhost:3000
  base-path: /ui
auth:
  type: oidc
  oauth2:
    issuers:
      - name: fake
        issuer: $idpURL
        audience: [local-registry]
        claims: {name: preferred_username, email: email, roles: groups}
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publish]}
        login:
          client-id: local-registry
          client-secret: \${OIDC_CLIENT_SECRET}
          label: Fake IdP
          self-login: true
  session:
    enable: true
YAML
    )
    stopServer
    OIDC_CLIENT_SECRET=$clientSecret startServer --config "$work/config-oidc.yaml" --anonymous-read=false
    unset clientSecret
    oidcReport=()
    if [ -n "${HURL_REPORT:-}" ]; then
      oidcReport=(--report-html "$HURL_REPORT/html-oidc" --report-junit "$HURL_REPORT/junit-oidc.xml")
    fi
    hurl --test --file-root "$here" --secrets-file "$secrets" --variable "url=$url" --variable "idp_url=$idpURL" ${oidcReport[@]+"${oidcReport[@]}"} ${HURL_OPTS:-} "${oidcScenarios[@]}" || status=$?
    if [ "$status" -ne 0 ]; then
      printServerLog
      echo "--- fakeidp log" >&2
      cat "$work/fakeidp.log" >&2
    fi
  fi
fi
exit "$status"

#!/usr/bin/env bash
# Runs the Hurl scenarios of the HTTP API against a fresh local-registry.
#
#   e2e/hurl/run.sh                     build, start a server on an empty asset path, run every scenario
#   e2e/hurl/run.sh products.hurl       run only these scenarios (seed/ always runs first)
#   e2e/hurl/run.sh auth/basic.hurl     run only these auth scenarios (see below)
#   URL=https://registry.example.com e2e/hurl/run.sh products.hurl
#                                       run against a running server: no build, no seed, no auth/
#
# The scenarios of auth/ need another configuration: once the others have run, the server is
# restarted on the same data with a configuration file holding the basic user alice, login
# sessions (auth.session.enable), and --anonymous-read=false.
#
# Environment:
#   PORT          port of the local server (default 18090)
#   HURL_REPORT   directory for the HTML and JUnit reports (default: none)
#   HURL_OPTS     extra hurl options, such as --very-verbose
#
# The upload token and alice's password are drawn for the run and handed to hurl through a
# secrets file: they never appear on a command line nor in the reports.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
port=${PORT:-18090}
work=$(mktemp -d)
pid=
# generated holds the file of upload-sessions.hurl and its parts, made for the run: --file-root
# only lets hurl read under $here.
generated="$here/fixtures/.generated"

cleanup() {
  if [ -n "$pid" ]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$work" "$generated"
}
trap cleanup EXIT

command -v hurl >/dev/null || { echo "hurl is not installed: https://hurl.dev/docs/installation.html" >&2; exit 1; }

cd "$here"
scenarios=()
authScenarios=()
if [ "$#" -gt 0 ]; then
  for scenario in "$@"; do
    case $scenario in
      auth/*) authScenarios+=("$scenario") ;;
      *) scenarios+=("$scenario") ;;
    esac
  done
else
  scenarios=(*.hurl)
  authScenarios=(auth/*.hurl)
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
  for hurl in *.hurl seed/*.hurl auth/*.hurl; do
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
exit "$status"

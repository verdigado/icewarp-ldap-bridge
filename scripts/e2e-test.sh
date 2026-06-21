#!/usr/bin/env bash
# Run the end-to-end tests against the live dev stack.
#
# The e2e tests are gated behind the `e2e` build tag so they stay out of plain
# `go test ./...` runs (which have no LDAP server). This wrapper supplies that
# tag and forwards any extra arguments to `go test`, e.g.:
#
#   scripts/e2e-test.sh                 # run the whole suite
#   scripts/e2e-test.sh -run TestBind   # run a single test
#
# It covers every package's e2e tests (the LDAP suite under test/e2e and the
# IceWarp client under internal/icewarp). Connection details default to the dev
# stack and can be overridden via the LDAP_E2E_* env vars (see
# test/e2e/config_test.go) and the ICEWARP_E2E_* env vars (see
# internal/icewarp/client_e2e_test.go).
#
# These can also be set in the .env file (override the path with ENV_FILE).
# Variables already present in the environment win over .env, which wins over
# the in-code defaults.
set -euo pipefail

cd "$(dirname "$0")/.."

# Load .env without clobbering variables already set in the environment, so an
# explicit `LDAP_E2E_URL=… scripts/e2e-test.sh` still takes precedence.
ENV_FILE="${ENV_FILE:-.env}"
if [ -f "$ENV_FILE" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line#"${line%%[![:space:]]*}"}" # strip leading whitespace
    case "$line" in '' | \#*) continue ;; esac
    line="${line#export }"
    key="${line%%=*}"
    val="${line#*=}"
    val="${val%\"}" val="${val#\"}" # strip optional surrounding quotes
    val="${val%\'}" val="${val#\'}"
    if [ -z "${!key:-}" ]; then
      export "$key=$val"
    fi
  done <"$ENV_FILE"
fi

# The image's default GOPATH (/go) isn't writable for the dev user, which breaks
# the module and sumdb caches. Fall back to a writable one when that's the case.
if [ ! -w "$(go env GOPATH)" ]; then
  export GOPATH="$HOME/go"
fi

# -count=1 disables the test cache: e2e tests depend on external server state,
# so a cached PASS would be misleading.
exec go test -tags e2e -count=1 -v "$@" ./...

#!/usr/bin/env bash
# Local guardrails: secret scan, formatting, vet, optional lint, tests.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# go may live outside the default PATH (Tower: ~/sdk/go/bin).
if ! command -v go >/dev/null 2>&1 && [ -x "$HOME/sdk/go/bin/go" ]; then
  PATH="$HOME/sdk/go/bin:$PATH"
fi
export PATH

find_gitleaks() {
  if command -v gitleaks >/dev/null 2>&1; then
    command -v gitleaks
  elif [ -x "$HOME/bin/gitleaks" ]; then
    echo "$HOME/bin/gitleaks"
  else
    return 1
  fi
}

fail=0

echo "== gitleaks =="
if gl="$(find_gitleaks)"; then
  "$gl" dir --no-banner --redact --config .gitleaks.toml . || fail=1
else
  echo "gitleaks not found (PATH or $HOME/bin/gitleaks)" >&2
  fail=1
fi

echo "== gofmt =="
unformatted="$(git ls-files -z -- '*.go' | xargs -0 -r gofmt -l)"
if [ -n "$unformatted" ]; then
  echo "These files need gofmt:" >&2
  echo "$unformatted" >&2
  fail=1
else
  echo "all tracked .go files formatted"
fi

echo "== go vet =="
go vet ./... || fail=1

echo "== golangci-lint =="
if command -v golangci-lint >/dev/null 2>&1; then
  golangci-lint run || fail=1
else
  echo "golangci-lint not installed, skipped"
fi

echo "== go test =="
go test ./... || fail=1

if [ "$fail" -ne 0 ]; then
  echo "check FAILED" >&2
  exit 1
fi
echo "check OK"

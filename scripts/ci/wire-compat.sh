#!/usr/bin/env bash
# Local replacement for the former GitHub workflow "Verify Go wire codec against
# pinned Pinex C++ 1.5.0" (DECISION_LOG §94): build the pinned C++ golden-fixture
# generator, compare its output with testdata, then run the Go codec tests.
set -Eeuo pipefail
ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
GO_BIN="${GO:-go}"
CXX_BIN="${CXX:-g++}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "== Build C++ fixture generator against pinned Pinex 1.5.0 headers ($CXX_BIN)"
"$CXX_BIN" -std=c++20 -O2 -Wall -Wextra \
    -I testdata/neta-cpp-1.5.0/source/include \
    testdata/neta-cpp-1.5.0/golden.cpp -o "$TMP/golden"
echo "== Compare C++ output with testdata/neta-cpp-1.5.0/golden.txt"
"$TMP/golden" > "$TMP/golden.txt"
diff -u testdata/neta-cpp-1.5.0/golden.txt "$TMP/golden.txt"
echo "== Go codec against C++ golden fixtures"
"$GO_BIN" test -count=1 ./internal/wire
echo "Wire compatibility result: PASS"

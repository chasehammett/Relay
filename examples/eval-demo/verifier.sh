#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
# Stand-in verifier. Like a real one, it backs a pass with evidence relay can
# check: a line the change made, from the evidence list in its prompt, and a
# test the test gate printed by name. It runs in the merged checkout.
case "$1" in
  *": FAIL"*)
    echo '{"pass":false,"summary":"a gate failed","requirements":[{"id":"R1","text":"the goal","status":"violated","evidence":["gate:build"]}],"issues":[{"title":"fix the failing gate","instructions":"make go build and go vet pass"}]}' ;;
  *)
    line=$(printf '%s' "$1" | grep -o 'file:[^ ]*\.go:[0-9][0-9]*' | grep -v '_test\.go' | head -n 1)
    test=$(go test -v ./... 2>/dev/null | sed -n 's/^--- PASS: \([A-Za-z0-9_]*\).*/\1/p' | tail -n 1)
    printf '{"pass":true,"summary":"gates pass and the change matches the goal","requirements":[{"id":"R1","text":"the goal","status":"satisfied","evidence":["%s","test:%s"]}],"issues":[]}\n' "$line" "$test" ;;
esac

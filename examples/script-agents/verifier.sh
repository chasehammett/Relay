#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
# Stand-in verifier. Like a real one, it must back a pass with evidence relay
# can check: a line the change made (from the evidence list in its prompt)
# and the test the gate printed by name.
case "$1" in
  *"gate check: FAIL"*)
    echo '{"pass":false,"summary":"checks fail","requirements":[{"id":"R1","text":"hello.sh prints hello","status":"violated","evidence":["gate:check"]}],"issues":[{"title":"fix hello","instructions":"make sh hello.sh print hello"}]}' ;;
  *)
    line=$(printf '%s' "$1" | grep -o 'file:hello\.sh:[0-9][0-9]*' | head -n 1)
    printf '{"pass":true,"summary":"hello.sh prints hello and the gate checked it","requirements":[{"id":"R1","text":"hello.sh prints hello","status":"satisfied","evidence":["%s","test:hello_prints_hello"]}],"issues":[]}\n' "$line" ;;
esac

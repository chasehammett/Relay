#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
# Runs relay end to end with shell-script agents. No API keys needed.
# Usage: ./examples/script-agents/demo.sh   (from the repo root)
set -e
# relay's own demo: it runs the config it just wrote, so trust it.
export RELAY_TRUST=1
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
go build -o "$ROOT/bin/relay" "$ROOT/cmd/relay"
DEMO=$(mktemp -d)
git -C "$DEMO" init -q -b main
git -C "$DEMO" -c user.name=demo -c user.email=demo@example.com commit -q --allow-empty -m init
git -C "$DEMO" config user.name demo
git -C "$DEMO" config user.email demo@example.com
"$ROOT/bin/relay" run -c "$ROOT/examples/script-agents/relay.json" -C "$DEMO" "add a hello script with a test"
echo
echo "demo repo: $DEMO"

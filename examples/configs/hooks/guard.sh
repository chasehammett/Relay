#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
# A pre_tool_hook for relay's harness. Each tool call arrives on stdin as one
# JSON object with tool, args and dir. Exit 0 lets it run; any other exit
# blocks it, and what this prints is the reason the model reads.
in=$(cat)
case "$in" in
  *'"path":"migrations/'*)
    echo "migrations are frozen: add a new migration instead of editing an old one"
    exit 1 ;;
  *'"path":".github/'*)
    echo "CI files are reviewed by people: describe the change you need in your answer instead"
    exit 1 ;;
esac
exit 0

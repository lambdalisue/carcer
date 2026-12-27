#!/bin/bash
# Runs inside the guest: records the run the host admitted. The rename makes the
# hook see the whole number or nothing.
set -euo pipefail
umask 077
mkdir -p "$HOME/.carcer"
printf '%s' "$1" >"$HOME/.carcer/verdict.tmp"
mv "$HOME/.carcer/verdict.tmp" "$HOME/.carcer/verdict"

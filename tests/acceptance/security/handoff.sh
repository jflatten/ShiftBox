#!/bin/sh
# Keep stdin available for PreToolUse or the staffed command loop.
set -eu
umask 077
exec python3 -I "$(dirname "$0")/handoff.py" "$@"

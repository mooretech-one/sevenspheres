#!/usr/bin/env bash
#
# SevenSpheres / run.sh
#
# Easy launcher for the Seven Spheres visual concept-mapping tool.
# This delegates to the full-featured spheres.sh (builds if needed,
# waits for readiness, opens 7 browser tabs for the views, and
# provides clean shutdown on Ctrl-C).
#
# Usage:
#   ./run.sh
#   BROWSER=google-chrome ./run.sh
#
# This script starts only the Seven Spheres application.
# It does not launch or autoload any Grok TUI session.

set -euo pipefail

cd "$(dirname "$0")"

echo "=== Seven Spheres ==="
echo "Starting the visual concept mapper..."
echo

exec ./spheres.sh "$@"

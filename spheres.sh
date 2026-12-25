#!/usr/bin/env bash
#
# Seven Spheres (SphereMaker) - Improved Launcher (Stage 1)
#
# Features:
# - Cross-platform browser opening (Linux/macOS/Windows via Git Bash)
# - Better server readiness detection (instead of blind sleep)
# - Proper cleanup on Ctrl-C (kills the Go process group)
# - Configurable ports and browser command
#
# Usage:
#   ./spheres.sh
#   BROWSER=google-chrome ./spheres.sh
#   PORTS="8080,8081" ./spheres.sh
#

set -euo pipefail

# Configuration (override via environment variables)
DATA_DIR="${DATA_DIR:-data}"
PORTS="${PORTS:-14285,14286,14287,14288,14289,14290,14291}"
BINARY="${BINARY:-./spheres}"
BROWSER="${BROWSER:-}"

# Resolve browser launcher
detect_browser() {
    if [[ -n "$BROWSER" ]]; then
        echo "$BROWSER"
        return
    fi

    case "$(uname -s)" in
        Darwin)
            echo "open"
            ;;
        Linux)
            if command -v xdg-open >/dev/null 2>&1; then
                echo "xdg-open"
            elif command -v firefox >/dev/null 2>&1; then
                echo "firefox"
            else
                echo "xdg-open"
            fi
            ;;
        MINGW*|MSYS*|CYGWIN*)
            # Windows Git Bash / MSYS
            echo "start"
            ;;
        *)
            echo "xdg-open"
            ;;
    esac
}

BROWSER_CMD=$(detect_browser)

echo "=== Seven Spheres Launcher (Stage 1) ==="
echo "Data dir : $DATA_DIR"
echo "Ports    : $PORTS"
echo "Browser  : $BROWSER_CMD"
echo

# Build if binary is missing or older than source
if [[ ! -x "$BINARY" || "$BINARY" -ot "spheres.go" ]]; then
    echo "Building spheres binary..."
    export PATH="$HOME/.local/go/bin:${PATH}"
    go build -o "$BINARY" spheres.go
    echo "Build complete."
fi

# Start the server in background with its own process group
echo "Starting servers..."
"$BINARY" &
SERVER_PID=$!

# Function to clean up
cleanup() {
    echo ""
    echo "Shutting down Seven Spheres (pid $SERVER_PID)..."
    if kill -0 "$SERVER_PID" 2>/dev/null; then
        # Kill the whole process group
        kill -- -"$SERVER_PID" 2>/dev/null || kill "$SERVER_PID" 2>/dev/null || true
        sleep 1
        kill -9 -- -"$SERVER_PID" 2>/dev/null || true
    fi
    echo "Cleanup done."
    exit 0
}

trap cleanup INT TERM EXIT

# Wait for at least one server to become ready
echo "Waiting for servers to become ready..."
READY=false
for i in {1..30}; do
    if curl -s --max-time 1 "http://localhost:14285/view" >/dev/null 2>&1 || \
       curl -s --max-time 1 "http://localhost:14286/view" >/dev/null 2>&1; then
        READY=true
        break
    fi
    sleep 0.3
done

if [[ "$READY" != "true" ]]; then
    echo "Warning: Servers did not respond within timeout. Launching browser anyway..."
fi

if [[ "${HEADLESS:-0}" == "1" ]]; then
    echo "HEADLESS=1 — server running (pid $SERVER_PID); Ctrl-C to stop."
    wait "$SERVER_PID"
    exit 0
fi

# Build list of URLs - Stage 2: Prefer single server + ?v=0..6 model
# This is much lighter than 7 separate servers.
PRIMARY_PORT="14285"
URLS=()
for v in 0 1 2 3 4 5 6; do
    URLS+=("http://localhost:${PRIMARY_PORT}/view?v=${v}")
done

echo "Using modern single-server model with 7 views (?v=0..6)"

echo "Opening ${#URLS[@]} tabs in browser..."
case "$BROWSER_CMD" in
    start)
        # Windows
        for url in "${URLS[@]}"; do
            cmd.exe /c start "" "$url" >/dev/null 2>&1 || true
        done
        ;;
    *)
        "$BROWSER_CMD" "${URLS[@]}" >/dev/null 2>&1 || true
        ;;
esac

echo ""
echo "Seven Spheres is running."
echo "Press Ctrl+C to stop all servers."

# Wait for the server process to exit (or for signal)
wait "$SERVER_PID" 2>/dev/null || true

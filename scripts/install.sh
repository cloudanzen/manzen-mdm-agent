#!/bin/bash
# Manzen MDM Agent — macOS install script
# Usage: sudo bash install.sh --token <ONE_TIME_TOKEN>
set -euo pipefail

RELEASE_OWNER="cloudanzen"
RELEASE_REPO="manzen-mdm-agent"
INSTALL_PATH="/usr/local/bin/manzen-agent"
PLIST_PATH="/Library/LaunchDaemons/com.manzen.agent.plist"
SERVER_URL="https://api.cloudanzen.com"
INTERVAL=900  # 15 minutes

case "$(uname -s)" in
  Darwin) ;;
  *) echo "This installer supports macOS only."; exit 1 ;;
esac

case "$(uname -m)" in
  arm64) AGENT_ARCH="darwin-arm64" ;;
  x86_64) AGENT_ARCH="darwin-amd64" ;;
  *) echo "Unsupported macOS architecture: $(uname -m)"; exit 1 ;;
esac

AGENT_URL="https://github.com/${RELEASE_OWNER}/${RELEASE_REPO}/releases/latest/download/manzen-agent-${AGENT_ARCH}"

TOKEN=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --token)
      if [[ $# -lt 2 || -z "$2" ]]; then
        echo "Missing value for --token"
        exit 1
      fi
      TOKEN="$2"
      shift 2
      ;;
    --server)
      if [[ $# -lt 2 || -z "$2" ]]; then
        echo "Missing value for --server"
        exit 1
      fi
      SERVER_URL="$2"
      shift 2
      ;;
    *) echo "Unknown option: $1"; exit 1 ;;
  esac
done

if [[ -z "$TOKEN" ]]; then
  echo "Usage: sudo bash install.sh --token <ENROLLMENT_TOKEN>"
  exit 1
fi

if [[ "$EUID" -ne 0 ]]; then
  echo "Please run as root (sudo)"
  exit 1
fi

echo "==> Downloading Manzen MDM Agent..."
mkdir -p "$(dirname "$INSTALL_PATH")"
TMP_AGENT="$(mktemp /tmp/manzen-agent.XXXXXX)"
trap 'rm -f "$TMP_AGENT"' EXIT
curl -fsSL "$AGENT_URL" -o "$TMP_AGENT"
chmod +x "$TMP_AGENT"
mv -f "$TMP_AGENT" "$INSTALL_PATH"
TMP_AGENT=""
trap - EXIT

echo "==> Enrolling device..."
"$INSTALL_PATH" enroll --token "$TOKEN" --server "$SERVER_URL"

echo "==> Installing LaunchDaemon..."
launchctl bootout "system/com.manzen.agent" >/dev/null 2>&1 || \
  launchctl unload -w "$PLIST_PATH" >/dev/null 2>&1 || true

XML_ESCAPE_SERVER_URL="$(printf '%s' "$SERVER_URL" | sed 's/&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g')"
cat > "$PLIST_PATH" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.manzen.agent</string>
  <key>ProgramArguments</key>
  <array>
    <string>${INSTALL_PATH}</string>
    <string>daemon</string>
    <string>--server</string>
    <string>${XML_ESCAPE_SERVER_URL}</string>
    <string>--interval</string>
    <string>15m</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/var/log/manzen-agent.log</string>
  <key>StandardErrorPath</key>
  <string>/var/log/manzen-agent.log</string>
</dict>
</plist>
EOF
chmod 0644 "$PLIST_PATH"

launchctl bootstrap system "$PLIST_PATH"

echo ""
echo "✅ Manzen MDM Agent installed and running."
echo "   Logs: /var/log/manzen-agent.log"
echo "   First check-in will appear in the ISMS dashboard within 1 minute."

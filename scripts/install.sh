#!/bin/bash
# Manzen MDM Agent — macOS install script
# Usage: sudo bash install.sh --token <ONE_TIME_TOKEN>
#        sudo bash install.sh --update   (replaces the agent, stays enrolled)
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

AGENT_FILE="manzen-agent-${AGENT_ARCH}"
RELEASE_URL="https://github.com/${RELEASE_OWNER}/${RELEASE_REPO}/releases/latest/download"

TOKEN=""
UPDATE=""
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
    --update)
      UPDATE=1
      shift
      ;;
    *) echo "Unknown option: $1"; exit 1 ;;
  esac
done

if [[ -z "$TOKEN" && -z "$UPDATE" ]]; then
  echo "Usage: sudo bash install.sh --token <ENROLLMENT_TOKEN> | --update"
  exit 1
fi

if [[ "$EUID" -ne 0 ]]; then
  echo "Please run as root (sudo)"
  exit 1
fi

if [[ -n "$UPDATE" && ! ( -f "$INSTALL_PATH" && -f "$PLIST_PATH" ) ]]; then
  echo "This Mac has no agent to update. Install it with --token."
  exit 1
fi

echo "==> Downloading Manzen MDM Agent..."
# Only root can enter this folder, so nobody can swap the file before it is
# checked and installed.
TMP_DIR="$(mktemp -d /tmp/manzen-agent.XXXXXX)"
trap 'rm -rf "$TMP_DIR"' EXIT
curl -fsSL "$RELEASE_URL/$AGENT_FILE" -o "$TMP_DIR/$AGENT_FILE"
if ! curl -fsSL "$RELEASE_URL/checksums.txt" -o "$TMP_DIR/checksums.txt"; then
  echo "The checksums of the release could not be loaded. Nothing was installed."
  exit 1
fi

echo "==> Checking the download..."
EXPECTED="$(awk -v file="$AGENT_FILE" '$2 == file { print $1 }' "$TMP_DIR/checksums.txt")"
ACTUAL="$(shasum -a 256 "$TMP_DIR/$AGENT_FILE" | awk '{ print $1 }')"
if [[ ! "$ACTUAL" =~ ^[0-9a-f]{64}$ || "$EXPECTED" != "$ACTUAL" ]]; then
  echo "The download does not match the checksum of the release. Nothing was installed."
  exit 1
fi

# Clear a "disabled" flag left by an earlier "unload -w", then start. bootout
# can finish just after it returns, so retry the bootstrap once.
start_service() {
  launchctl enable "system/com.manzen.agent"
  if ! launchctl bootstrap system "$PLIST_PATH" 2>/dev/null; then
    sleep 2
    launchctl bootstrap system "$PLIST_PATH"
  fi
}

mkdir -p "$(dirname "$INSTALL_PATH")"
chmod 0755 "$TMP_DIR/$AGENT_FILE"
mv -f "$TMP_DIR/$AGENT_FILE" "$INSTALL_PATH"

if [[ -n "$UPDATE" ]]; then
  echo "==> Restarting the agent..."
  # A service that is not loaded can't be restarted. Then start it from its file.
  if ! launchctl kickstart -k system/com.manzen.agent 2>/dev/null && ! start_service; then
    echo "The new agent is installed, but it does not run, so this Mac sends no check-ins."
    echo "Restart this Mac. If that does not help, look at /var/log/manzen-agent.log."
    exit 1
  fi
  "$INSTALL_PATH" version
  exit 0
fi

echo "==> Enrolling device..."
"$INSTALL_PATH" enroll --token "$TOKEN" --server "$SERVER_URL"

echo "==> Installing LaunchDaemon..."
# Stop a previous install. bootout also stops one started by the old
# "launchctl load -w"; it fails when nothing is loaded, which is fine.
# Don't fall back to "unload -w": it marks the service disabled, and the
# bootstrap below would then fail.
launchctl bootout "system/com.manzen.agent" >/dev/null 2>&1 || true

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
chown root:wheel "$PLIST_PATH"
chmod 0644 "$PLIST_PATH"

start_service

echo ""
echo "✅ Manzen MDM Agent installed and running."
echo "   Logs: /var/log/manzen-agent.log"
echo "   First check-in will appear in the ISMS dashboard within 1 minute."

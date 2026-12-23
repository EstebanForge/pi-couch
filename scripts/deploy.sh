#!/usr/bin/env bash
# Local deploy: build, install, restart the user service, then prove the
# running server is the build this tree carries.
set -euo pipefail
cd "$(dirname "$0")/.."

version="$(sed -n 's/^const Version = "\(.*\)"$/\1/p' internal/server/version.go)"
if [ -z "$version" ]; then
	echo "deploy: cannot read Version from internal/server/version.go" >&2
	exit 1
fi

./scripts/build.sh

installed="$HOME/.local/bin/pi-couch"
mkdir -p "$HOME/.local/bin"
install -m 755 bin/pi-couch "$installed"

got="$("$installed" --version)"
if [ "$got" != "$version" ]; then
	echo "deploy: installed binary reports '$got', want '$version'" >&2
	exit 1
fi

if command -v systemctl >/dev/null 2>&1; then
	systemctl --user restart pi-couch
fi

url="${PICOUCH_URL:-http://127.0.0.1:8090}"
ready=0
for _ in $(seq 1 40); do
	if curl -fsS --max-time 2 "$url/healthz" >/dev/null 2>&1; then
		ready=1
		break
	fi
	sleep 0.25
done
if [ "$ready" != "1" ]; then
	echo "deploy: $url/healthz did not answer" >&2
	exit 1
fi

token="${PICOUCH_ACCESS_TOKEN:-}"
if [ -z "$token" ] && [ -r "$HOME/.config/pi-couch/env" ]; then
	token="$(sed -n 's/^PICOUCH_ACCESS_TOKEN=//p' "$HOME/.config/pi-couch/env" | tail -n 1)"
fi
if [ -n "$token" ]; then
	running="$(
		printf 'header = "Authorization: Bearer %s"\n' "$token" |
			curl -fsS -K - "$url/api/version" |
			sed -n 's/.*"version":"\([^"]*\)".*/\1/p'
	)"
	if [ "$running" != "$version" ]; then
		echo "deploy: running server reports '$running', want '$version'" >&2
		exit 1
	fi
fi

echo "deploy: $version live at $url"

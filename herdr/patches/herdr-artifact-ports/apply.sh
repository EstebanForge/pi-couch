#!/usr/bin/env bash
# Re-apply the CLI patch after a herdr-artifact update: pinned serve ports
# (review 7501, content 7502, proxy base 7600) so a local port forward can
# carry them, and the prune command for retention. Fails loudly when
# upstream moved the code the patch touches: refresh the patch first.
#
# Requires the herdr-mods checkout (default ~/Apps/herdr-mods) at the
# version the patch was made against (ccb1f3bf), with a clean tree, and
# builds + installs the CLI to ~/.local/bin.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
checkout="${HERDR_MODS_CHECKOUT:-$HOME/Apps/herdr-mods}"

cd "$checkout"
git apply --check "$here/herdr-artifact-ports.patch"
git apply "$here/herdr-artifact-ports.patch"
cargo build --release --manifest-path artifacts/cli/Cargo.toml
install -m 755 artifacts/cli/target/release/herdr-artifact "$HOME/.local/bin/herdr-artifact"
echo "installed: $HOME/.local/bin/herdr-artifact"

default:
    @just --list

# Build web SPA and Go binary to bin/pi-couch
build:
    ./scripts/build.sh

# Build, install, restart the user service, verify version and healthz
deploy:
    ./scripts/deploy.sh

# Run local CI gates (Go, web checks, unit and mobile browser tests)
ci:
    ./scripts/ci.sh

# Build the SPA and run real Chromium phone-browser tests
test-e2e:
    cd web && npm run test:e2e

# Run Go tests only
test-go *args:
    go test ./... {{args}}

# Run Web checks only (tsc + biome)
check-web:
    cd web && npm run check

# Build Android debug APK
apk:
    cd android && ./gradlew assembleDebug

# Sign darwin release binaries in dist/ (Developer ID; DIST_DIR=... just release-sign)
release-sign:
    ./scripts/sign-release.sh

# Notarize the universal zip and regenerate checksums (DIST_DIR=... just notarize-release)
notarize-release:
    ./scripts/notarize-release.sh

# Full local release pipeline: gate, cross-build, sign, notarize, publish
release:
    ./scripts/release.sh

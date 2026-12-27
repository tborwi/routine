#!/usr/bin/env bash
# Builds the Routine Wear OS app in Docker: no Android Studio needed.
# Output: routine-wearos.apk next to this script.
# Signing: keystore.properties here (storeFile, storePassword, keyAlias, keyPassword) or the
# ROUTINE_KEYSTORE* variables; without them the APK is signed with a throwaway debug key.
set -euo pipefail
cd "$(dirname "$0")"
GV=8.11.1
IMAGE=ghcr.io/cirruslabs/android-sdk:35
mkdir -p .cache
MOUNTS=(-v "$PWD":/src -v "$PWD/.cache":/cache)
ENVS=(-e GRADLE_USER_HOME=/cache/gradle -e HOME=/cache -e ROUTINE_VERSION="${ROUTINE_VERSION:-}")
if [ -f keystore.properties ]; then
  KS=$(sed -n 's/^storeFile=//p' keystore.properties)
  MOUNTS+=(-v "$KS":"$KS":ro)
elif [ -n "${ROUTINE_KEYSTORE:-}" ]; then
  # -e NAME passes the value through without putting it on a command line
  MOUNTS+=(-v "$ROUTINE_KEYSTORE":"$ROUTINE_KEYSTORE":ro)
  ENVS+=(-e ROUTINE_KEYSTORE -e ROUTINE_KEYSTORE_PASSWORD -e ROUTINE_KEY_ALIAS -e ROUTINE_KEY_PASSWORD)
fi
docker run --rm -u "$(id -u):$(id -g)" "${ENVS[@]}" \
  "${MOUNTS[@]}" -w /src "$IMAGE" bash -c "
    set -e
    if [ ! -x /cache/gradle-$GV/bin/gradle ]; then
      curl -fsSL -o /cache/g.zip https://services.gradle.org/distributions/gradle-$GV-bin.zip
      (cd /cache && unzip -q g.zip && rm g.zip)
    fi
    echo sdk.dir=\$ANDROID_HOME > local.properties
    /cache/gradle-$GV/bin/gradle --no-daemon -q assembleRelease
  "
cp app/build/outputs/apk/release/app-release.apk routine-wearos.apk
echo "Built routine-wearos.apk"

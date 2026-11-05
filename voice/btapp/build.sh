#!/bin/sh
# Builds dist/btapp.apk (org.librestation.bt) with aapt2, javac, d8, zipalign and apksigner.
set -eu
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
sdk=${ANDROID_SDK:-}
if [ -z "$sdk" ] && [ "$(uname -s)" = Darwin ]; then
    sdk=$HOME/Library/Android/sdk
fi
[ -n "$sdk" ] || { echo "ANDROID_SDK is required (or use the macOS default $HOME/Library/Android/sdk)" >&2; exit 1; }
platform=${ANDROID_PLATFORM:-android-28}
bt=$sdk/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-34.0.0}
jar=$sdk/platforms/$platform/android.jar
out=${BUILD_OUTPUT_DIR:-$here/../dist}
ks=$out/btapp.keystore
[ -f "$jar" ] || { echo "missing Android platform: $jar" >&2; exit 1; }
for t in aapt2 d8 zipalign apksigner; do
    [ -x "$bt/$t" ] || { echo "missing $t in $bt" >&2; exit 1; }
done
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The key only identifies this app for updates; it is generated once and never committed.
if [ ! -f "$ks" ]; then
    keytool -genkeypair -keystore "$ks" -storepass librestation -keypass librestation \
        -alias btapp -keyalg RSA -keysize 2048 -validity 36500 -dname "CN=librestation bt" >/dev/null
fi

"$bt/aapt2" link -o "$tmp/base.apk" -I "$jar" --manifest "$here/AndroidManifest.xml" --min-sdk-version 28 --target-sdk-version 25
mkdir "$tmp/classes"
javac -source 8 -target 8 -bootclasspath "$jar" -d "$tmp/classes" "$here"/src/org/librestation/bt/*.java
"$bt/d8" --min-api 28 --lib "$jar" --output "$tmp" "$tmp"/classes/org/librestation/bt/*.class
(cd "$tmp" && zip -q base.apk classes.dex)
"$bt/zipalign" -f 4 "$tmp/base.apk" "$tmp/aligned.apk"
"$bt/apksigner" sign --ks "$ks" --ks-pass pass:librestation --key-pass pass:librestation --out "$out/btapp.apk" "$tmp/aligned.apk"
echo "built $out/btapp.apk"

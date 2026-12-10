#!/usr/bin/env bash
# Makes the app installers after `flutter build TARGET --release`. Run from
# the repository root:
#   packaging/client-installers.sh linux|windows|macos TAG OUT
# linux: .deb and .rpm (needs nfpm); windows: setup.exe (needs Inno
# Setup's iscc); macos: .dmg with the app and an Applications link.
set -euo pipefail

# render FILE VAR=VALUE... prints a copy of an nfpm file with ${VAR} filled in.
render() {
  local f=$1 tmp
  shift
  tmp=$(mktemp --suffix=.yaml 2>/dev/null || mktemp)
  cp "$f" "$tmp"
  for kv in "$@"; do
    local k=${kv%%=*} v=${kv#*=}
    # | is not in any of the values (paths and versions).
    sed -i.bak "s|\${$k}|$v|g" "$tmp"
  done
  echo "$tmp"
}
target=$1 tag=$2 out=$3
version=${tag#v}
# Package versions must start with a digit; PR builds use 0.0.0-prN.
[[ "$version" =~ ^[0-9] ]] || version=0.0.0-${version}
# Windows file versions are numbers only.
numver=${version%%-*}
mkdir -p "$out"
case "$target" in
  linux)
    cfg=$(render packaging/linux/client.yaml VERSION="$version" \
      BUNDLE="$PWD/client/build/linux/x64/release/bundle" \
      ICON="$PWD/client/macos/Runner/Assets.xcassets/AppIcon.appiconset/app_icon_256.png")
    nfpm package -f "$cfg" -p deb -t "$out/amaxvms-client-$tag-linux-amd64.deb"
    nfpm package -f "$cfg" -p rpm -t "$out/amaxvms-client-$tag-linux-x86_64.rpm"
    ;;
  windows)
    iscc //Q "//DAppVersion=$version" "//DNumVersion=$numver" \
      "//DSource=$(cygpath -w "$(realpath client/build/windows/x64/runner/Release)")" \
      "//DOutDir=$(cygpath -w "$(realpath "$out")")" packaging/windows/client.iss
    ;;
  macos)
    stage=$(mktemp -d)
    cp -R "client/build/macos/Build/Products/Release/Amax VMS.app" "$stage/"
    ln -s /Applications "$stage/Applications"
    # hdiutil on CI runners sometimes reports the disk busy; try again.
    for i in 1 2 3; do
      hdiutil create -volname "Amax VMS" -srcfolder "$stage" -ov -format UDZO \
        "$out/amaxvms-client-$tag-macos.dmg" && break
      [ "$i" = 3 ] && exit 1
      sleep 10
    done
    ;;
  *)
    echo "no installer for $target" >&2
    exit 1
    ;;
esac
ls -l "$out"

#!/usr/bin/env bash
# Makes the one Amax VMS installer for a platform, with the server and the
# app (and on Linux the relay) as parts to choose from. Run from the
# repository root after `flutter build TARGET --release` and
# packaging/stage-server.sh:
#
#   windows: packaging/installer.sh windows TAG OUT SERVER_DIR
#            amaxvms-TAG-windows-x64-setup.exe (needs Inno Setup's iscc)
#   macos:   packaging/installer.sh macos TAG OUT SERVER_AMD64 SERVER_ARM64
#            amaxvms-TAG-macos.pkg (needs lipo, pkgbuild, productbuild)
#   linux:   packaging/installer.sh linux TAG OUT SERVER_DIR ARCH [CLIENT=yes|no]
#            amaxvms-TAG-linux-ARCH-installer.run (needs nfpm and Go), with
#            the server, the relay and, with CLIENT=yes (amd64 only), the
#            app. Their .deb and .rpm packages also go in OUT on their own,
#            for installing with apt or dnf directly.
#
# SERVER_DIR is a staged server folder; the app comes from client/build.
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
  windows)
    server=$4
    iscc //Q "//DAppVersion=$version" "//DNumVersion=$numver" \
      "//DServer=$(cygpath -w "$(realpath "$server")")" \
      "//DClient=$(cygpath -w "$(realpath client/build/windows/x64/runner/Release)")" \
      "//DOutDir=$(cygpath -w "$(realpath "$out")")" packaging/windows/amaxvms.iss
    # Inno names it from AppVersion; use the release's tag.
    if [ "$version" != "${tag#v}" ] || [ "${tag:0:1}" != v ]; then
      mv "$out/amaxvms-v$version-windows-x64-setup.exe" "$out/amaxvms-$tag-windows-x64-setup.exe"
    fi
    ;;

  macos)
    amd64=$4 arm64=$5
    work=$(mktemp -d)
    # The server, for Intel and Apple silicon in one.
    root=$work/server-root
    dest=$root/usr/local/amaxvms
    mkdir -p "$dest"
    for b in amaxvms mediamtx; do
      lipo -create -output "$dest/$b" "$amd64/$b" "$arm64/$b"
      chmod 755 "$dest/$b"
    done
    cp "$amd64"/MEDIAMTX-LICENSE "$amd64"/YOLOX-LICENSE "$amd64"/README.md "$dest/" 2>/dev/null || true
    # ONNX Runtime's macOS library is already universal.
    cp "$amd64"/libonnxruntime.dylib "$amd64"/ONNXRUNTIME-LICENSE "$amd64"/ONNXRUNTIME-NOTICES.txt "$dest/" 2>/dev/null || true
    pkgbuild --root "$root" --identifier com.amaxvms.server --version "$version" \
      --scripts packaging/macos/scripts --install-location / "$work/server.pkg"
    # The app.
    app=$work/app
    mkdir -p "$app"
    cp -R "client/build/macos/Build/Products/Release/Watchglass.app" "$app/"
    # Not relocatable: see packaging/macos/app-component.plist.
    pkgbuild --root "$app" --component-plist packaging/macos/app-component.plist \
      --identifier com.amaxvms.app --version "$version" \
      --scripts packaging/macos/app-scripts --install-location /Applications "$work/app.pkg"
    sed "s|@VERSION@|$version|g" packaging/macos/distribution.xml > "$work/distribution.xml"
    productbuild --distribution "$work/distribution.xml" --package-path "$work" \
      "$out/amaxvms-$tag-macos.pkg"
    ;;

  linux)
    server=$4 arch=$5 client=${6:-no}
    rpmarch=x86_64
    [ "$arch" = arm64 ] && rpmarch=aarch64
    payload=$(mktemp -d)
    cfg=$(render packaging/linux/server.yaml ARCH="$arch" VERSION="$version" PKG="$server")
    nfpm package -f "$cfg" -p deb -t "$payload/server.deb"
    nfpm package -f "$cfg" -p rpm -t "$payload/server.rpm"
    relay=$(mktemp -d)/amaxrelay
    (cd server && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$relay" ./cmd/amaxrelay)
    cfg=$(render packaging/linux/relay.yaml ARCH="$arch" VERSION="$version" BIN="$relay")
    nfpm package -f "$cfg" -p deb -t "$payload/relay.deb"
    nfpm package -f "$cfg" -p rpm -t "$payload/relay.rpm"
    if [ "$client" = yes ]; then
      cfg=$(render packaging/linux/client.yaml VERSION="$version" \
        BUNDLE="$PWD/client/build/linux/x64/release/bundle" \
        ICON="$PWD/client/macos/Runner/Assets.xcassets/AppIcon.appiconset/app_icon_256.png")
      nfpm package -f "$cfg" -p deb -t "$payload/client.deb"
      nfpm package -f "$cfg" -p rpm -t "$payload/client.rpm"
      cp "$payload/client.deb" "$out/amaxvms-client-$tag-linux-amd64.deb"
      cp "$payload/client.rpm" "$out/amaxvms-client-$tag-linux-x86_64.rpm"
    fi
    cp "$payload/server.deb" "$out/amaxvms-server-$tag-linux-$arch.deb"
    cp "$payload/server.rpm" "$out/amaxvms-server-$tag-linux-$rpmarch.rpm"
    cp "$payload/relay.deb" "$out/amaxrelay-$tag-linux-$arch.deb"
    cp "$payload/relay.rpm" "$out/amaxrelay-$tag-linux-$rpmarch.rpm"
    run=$out/amaxvms-$tag-linux-$arch-installer.run
    sed "s|@VERSION@|$version|" packaging/linux/installer-header.sh > "$run"
    tar -czf - -C "$payload" . >> "$run"
    chmod 755 "$run"
    ;;

  *)
    echo "no installer for $target" >&2
    exit 1
    ;;
esac
ls -l "$out"

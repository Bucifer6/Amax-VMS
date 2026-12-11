#!/usr/bin/env bash
# Makes the server installers from staged server folders (stage-server.sh).
# Run from the repository root on the system that builds them:
#   linux:   packaging/server-installers.sh linux TAG STAGED_AMD64 STAGED_ARM64 OUT
#            (.deb and .rpm for each; needs nfpm)
#   windows: packaging/server-installers.sh windows TAG STAGED_AMD64 OUT
#            (setup.exe; needs Inno Setup's iscc)
#   darwin:  packaging/server-installers.sh darwin TAG STAGED_AMD64 STAGED_ARM64 OUT
#            (one .pkg for Intel and Apple silicon; needs lipo and pkgbuild)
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
target=$1 tag=$2
version=${tag#v}
# Package versions must start with a digit; PR builds use 0.0.0-prN.
[[ "$version" =~ ^[0-9] ]] || version=0.0.0-${version}
# Windows file versions are numbers only.
numver=${version%%-*}
case "$target" in
  linux)
    amd64=$3 arm64=$4 out=$5
    mkdir -p "$out"
    for a in amd64 arm64; do
      pkg=$amd64 rpmarch=x86_64
      [ "$a" = arm64 ] && pkg=$arm64 rpmarch=aarch64
      cfg=$(render packaging/linux/server.yaml ARCH="$a" VERSION="$version" PKG="$pkg")
      nfpm package -f "$cfg" -p deb -t "$out/amaxvms-server-$tag-linux-$a.deb"
      nfpm package -f "$cfg" -p rpm -t "$out/amaxvms-server-$tag-linux-$rpmarch.rpm"
    done
    ;;
  windows)
    src=$3 out=$4
    mkdir -p "$out"
    iscc //Q "//DAppVersion=$version" "//DNumVersion=$numver" "//DSource=$(cygpath -w "$(realpath "$src")")" \
      "//DOutDir=$(cygpath -w "$(realpath "$out")")" packaging/windows/server.iss
    ;;
  darwin)
    amd64=$3 arm64=$4 out=$5
    mkdir -p "$out"
    root=$(mktemp -d)
    dest=$root/usr/local/amaxvms
    mkdir -p "$dest"
    for b in amaxvms mediamtx; do
      lipo -create -output "$dest/$b" "$amd64/$b" "$arm64/$b"
      chmod 755 "$dest/$b"
    done
    cp "$amd64"/MEDIAMTX-LICENSE "$amd64"/YOLOX-LICENSE "$amd64"/README.md "$dest/" 2>/dev/null || true
    # ONNX Runtime's macOS library is already universal (Intel and Apple silicon).
    cp "$amd64"/libonnxruntime.dylib "$amd64"/ONNXRUNTIME-LICENSE "$amd64"/ONNXRUNTIME-NOTICES.txt "$dest/" 2>/dev/null || true
    pkgbuild --root "$root" --identifier com.amaxvms.server --version "$version" \
      --scripts packaging/macos/scripts --install-location / \
      "$out/amaxvms-server-$tag-macos.pkg"
    ;;
  *)
    echo "unknown target $target" >&2
    exit 1
    ;;
esac
ls -l "$out"

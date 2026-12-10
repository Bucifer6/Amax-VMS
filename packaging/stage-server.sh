#!/usr/bin/env bash
# Builds the server for one OS and architecture and puts it, MediaMTX and
# the licences in OUT/amaxvms-TAG-OS-ARCH. Run from the repository root.
#   packaging/stage-server.sh OS ARCH TAG MEDIAMTX_VERSION OUT
# MEDIAMTX_VERSION is a MediaMTX release tag such as v1.15.0. Needs gh.
set -euo pipefail
os=$1 arch=$2 tag=$3 mtx=$4 out=$5
name=amaxvms-$tag-$os-$arch
pkg=$out/$name
mkdir -p "$pkg"
ext=""
[ "$os" = windows ] && ext=".exe"
(cd server && CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
  -ldflags "-s -w -X github.com/Bucifer6/amax-vms/server/internal/api.Version=$tag" \
  -o "../$pkg/amaxvms$ext" ./cmd/amaxvms)
# MediaMTX names arm64 Linux builds arm64 or arm64v8 depending on version.
asset=$(gh api "repos/bluenviron/mediamtx/releases/tags/$mtx" --jq '.assets[].name' |
  grep -E "_${os}_${arch}(v8)?\.(tar\.gz|zip)$" | head -1 || true)
if [ -z "$asset" ]; then
  echo "No MediaMTX $mtx build for $os/$arch" >&2
  exit 1
fi
tmp=$out/mtx-$os-$arch
mkdir -p "$tmp"
gh release download "$mtx" -R bluenviron/mediamtx -p "$asset" -D "$tmp" --clobber
case "$asset" in
  *.zip)
    if command -v unzip >/dev/null; then
      unzip -q -o "$tmp/$asset" -d "$tmp"
    else
      7z x -y -o"$tmp" "$tmp/$asset" >/dev/null
    fi
    ;;
  *) tar -xzf "$tmp/$asset" -C "$tmp" ;;
esac
cp "$tmp/mediamtx$ext" "$pkg/"
cp "$tmp/LICENSE" "$pkg/MEDIAMTX-LICENSE" 2>/dev/null || true
# ONNX Runtime (MIT), which runs the AI models much faster than the
# built-in engine. Without it the server still works, more slowly.
ortv=${ORT_VERSION:-1.23.2}
case "$os/$arch" in
  linux/amd64) ortpkg=onnxruntime-linux-x64-$ortv.tgz lib=libonnxruntime.so ;;
  linux/arm64) ortpkg=onnxruntime-linux-aarch64-$ortv.tgz lib=libonnxruntime.so ;;
  windows/amd64) ortpkg=onnxruntime-win-x64-$ortv.zip lib=onnxruntime.dll ;;
  darwin/*) ortpkg=onnxruntime-osx-universal2-$ortv.tgz lib=libonnxruntime.dylib ;;
esac
ortdir=$out/ort-$os-$arch
mkdir -p "$ortdir"
curl -fsSL -o "$ortdir/$ortpkg" "https://github.com/microsoft/onnxruntime/releases/download/v$ortv/$ortpkg"
case "$ortpkg" in
  *.zip)
    if command -v unzip >/dev/null; then
      unzip -q -o "$ortdir/$ortpkg" -d "$ortdir"
    else
      7z x -y -o"$ortdir" "$ortdir/$ortpkg" >/dev/null
    fi
    ;;
  *) tar -xzf "$ortdir/$ortpkg" -C "$ortdir" ;;
esac
ortroot=$ortdir/${ortpkg%.*}
cp -L "$ortroot/lib/$lib" "$pkg/$lib"
cp "$ortroot/LICENSE" "$pkg/ONNXRUNTIME-LICENSE"
cp "$ortroot/ThirdPartyNotices.txt" "$pkg/ONNXRUNTIME-NOTICES.txt"
# The built-in person and vehicle model (Apache License 2.0).
cp server/internal/detect/YOLOX-LICENSE "$pkg/YOLOX-LICENSE"
cp README.md "$pkg/"
echo "$pkg"

#!/bin/sh
# make-golden.sh rebuilds ../mediamtx_golden.json from MediaMTX's own code.
#
# It builds a throwaway module named github.com/bluenviron/mediamtx with:
#   - MediaMTX v1.22.1's internal/playback and internal/recordstore, copied
#     unchanged, except one struct literal in muxer_mp4.go that needs Go 1.27;
#   - MediaMTX's auth, logger and test helpers and httpp handlers, copied;
#   - the small stubs in this folder for conf, defs and the httpp server;
#   - golden_gen_test.go, which builds fMP4 segments with mediacommon, runs
#     the original handlers over HTTP and records every answer.
#
# Needs Go 1.26 and network access to the Go module proxy.
# Usage, from server/: sh internal/recordings/testdata/mtxgolden/make-golden.sh
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/../mediamtx_golden.json"
WORK=$(mktemp -d)
trap 'chmod -R u+w "$WORK"; rm -rf "$WORK"' EXIT

mkdir "$WORK/mod" "$WORK/src"
cd "$WORK/mod"
cat > go.mod <<'MOD'
module github.com/bluenviron/mediamtx

go 1.26.0
MOD

# MediaMTX itself needs Go 1.27 to build, so "go mod download" refuses to
# unpack it. Take the module zip and unpack it here.
ZIP=$(go mod download -json github.com/bluenviron/mediamtx@v1.22.1 2>/dev/null |
	sed -n 's/.*"Zip": "\(.*\)",*$/\1/p')
if [ -z "$ZIP" ] || [ ! -f "$ZIP" ]; then
	curl -fsSL -o "$WORK/mediamtx.zip" https://proxy.golang.org/github.com/bluenviron/mediamtx/@v/v1.22.1.zip
	ZIP="$WORK/mediamtx.zip"
fi
unzip -q "$ZIP" -d "$WORK/src"
M="$WORK/src/github.com/bluenviron/mediamtx@v1.22.1/internal"

mkdir -p internal/conf internal/auth internal/logger internal/defs internal/test \
	internal/protocols/httpp internal/recordstore internal/playback

for f in "$M"/recordstore/*.go; do
	case "$f" in *_test.go) ;; *) cp "$f" internal/recordstore/ ;; esac
done
for f in "$M"/playback/*.go; do
	case "$f" in *_test.go) ;; *) cp "$f" internal/playback/ ;; esac
done
cp "$M"/auth/credentials.go "$M"/auth/error.go "$M"/auth/log_and_delay_error.go \
	"$M"/auth/request.go "$M"/auth/result.go internal/auth/
cp "$M"/logger/writer.go "$M"/logger/level.go internal/logger/
cp "$M"/protocols/httpp/handler_origin.go "$M"/protocols/httpp/handler_server_header.go \
	"$M"/protocols/httpp/handler_filter_requests.go "$M"/protocols/httpp/handler_write_timeout.go \
	"$M"/protocols/httpp/remote_addr.go internal/protocols/httpp/
cp "$M"/test/auth_manager.go "$M"/test/logger.go internal/test/
chmod -R u+w internal

cp "$HERE"/conf.go internal/conf/conf.go
cp "$HERE"/defs.go internal/defs/api.go
cp "$HERE"/httpp_server.go internal/protocols/httpp/server.go
cp "$HERE"/golden_addr.go "$HERE"/golden_gen_test.go "$HERE"/golden_util_test.go internal/playback/

# Go 1.26 cannot set promoted fields in a struct literal; name the embedded struct.
perl -0pi -e 's/&muxerMP4Track\{\n(\s*)ID:        track.ID,\n\s*TimeScale: track.TimeScale,\n\s*Codec:     track.Codec,\n(\s*)\}/&muxerMP4Track{Track: pmp4.Track{\n$1ID:        track.ID,\n$1TimeScale: track.TimeScale,\n$1Codec:     track.Codec,\n$2}}/' \
	internal/playback/muxer_mp4.go

go get github.com/gin-gonic/gin@v1.12.0 github.com/bluenviron/mediacommon/v2@v2.10.1 \
	github.com/abema/go-mp4@v1.7.4 github.com/google/uuid@v1.6.0 golang.org/x/sync@v0.25.0
go mod tidy
GIN_MODE=release GOLDEN_OUT="$OUT" go test -count=1 -run TestGenerateGolden ./internal/playback/
echo "wrote $OUT"

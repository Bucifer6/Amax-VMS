#!/usr/bin/env bash
# Makes the Apple Distribution certificate the iOS TestFlight workflow signs
# with, without a Mac. Runs in Git Bash on Windows, or Terminal on macOS/Linux.
#
#   packaging/ios/apple-signing.sh request            # step 1: key + request
#   packaging/ios/apple-signing.sh p12 distribution.cer   # step 3: .p12 for GitHub
#
# Step 2 happens on developer.apple.com (docs/ios-app.md). The private key
# stays in the folder below on this computer; keep that folder safe.
set -euo pipefail
dir="${WATCHGLASS_SIGNING_DIR:-$HOME/watchglass-signing}"
mkdir -p "$dir"
chmod 700 "$dir" 2>/dev/null || true

case "${1:-}" in
  request)
    if [ -e "$dir/distribution.key" ]; then
      echo "A key already exists in $dir; delete it first to start again." >&2
      exit 1
    fi
    openssl genrsa -out "$dir/distribution.key" 2048
    openssl req -new -key "$dir/distribution.key" -out "$dir/distribution.certSigningRequest" \
      -subj "/CN=Watchglass Distribution/O=Amax"
    echo
    echo "Made $dir/distribution.certSigningRequest"
    echo "Upload it at developer.apple.com > Certificates > + > Apple Distribution,"
    echo "download the .cer file, then run: $0 p12 <path to the .cer>"
    ;;
  p12)
    cer="${2:?give the path of the .cer file Apple made}"
    [ -e "$dir/distribution.key" ] || { echo "No key in $dir: run '$0 request' first." >&2; exit 1; }
    openssl x509 -inform DER -in "$cer" -out "$dir/distribution.pem"
    password=$(openssl rand -hex 16)
    # 3DES + SHA-1 so every macOS keychain can import it.
    openssl pkcs12 -export -inkey "$dir/distribution.key" -in "$dir/distribution.pem" \
      -name "Watchglass Distribution" -keypbe PBE-SHA1-3DES -certpbe PBE-SHA1-3DES -macalg sha1 \
      -passout "pass:$password" -out "$dir/distribution.p12"
    openssl base64 -A -in "$dir/distribution.p12" > "$dir/IOS_DIST_P12_BASE64.txt"
    printf '%s' "$password" > "$dir/IOS_DIST_P12_PASSWORD.txt"
    echo
    echo "Done. Paste these two files into GitHub secrets of the same names:"
    echo "  $dir/IOS_DIST_P12_BASE64.txt"
    echo "  $dir/IOS_DIST_P12_PASSWORD.txt"
    ;;
  *)
    sed -n '2,10p' "$0"
    exit 2
    ;;
esac

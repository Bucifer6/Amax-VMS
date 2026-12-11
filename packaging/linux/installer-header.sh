#!/bin/sh
# Amax VMS installer for Linux. One file with every part; it asks which to
# install and installs them with the system's package manager (apt, dnf or
# zypper), so updates and removal work the usual way.
#
#   sudo sh amaxvms-VERSION-linux-ARCH-installer.run
#   sudo sh amaxvms-...-installer.run --components server,client --yes
#
# Parts: server (records the cameras; a service, set up from the app on
# first run), client (the Amax VMS app), relay (remote access without
# port forwarding, for an internet-facing server).
set -eu
VERSION="@VERSION@"

usage() {
  cat <<USAGE
Amax VMS $VERSION installer

  --components LIST   install these without asking: server, client, relay
                      (comma-separated)
  --relay-domain NAME the relay's domain, such as relay.example.com
  --yes               don't ask; with no --components, installs the server
                      and the app (those that are in this installer)
  --extract DIR       only unpack the packages into DIR
USAGE
}

components="" domain="" yes=0 extract=""
while [ $# -gt 0 ]; do
  case "$1" in
    --components) components=$2; shift 2 ;;
    --components=*) components=${1#*=}; shift ;;
    --relay-domain) domain=$2; shift 2 ;;
    --relay-domain=*) domain=${1#*=}; shift ;;
    --yes|-y) yes=1; shift ;;
    --extract) extract=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option $1" >&2; usage >&2; exit 2 ;;
  esac
done

unpack() {
  line=$(awk '/^__PAYLOAD_BELOW__$/ { print NR + 1; exit }' "$0")
  tail -n +"$line" "$0" | tar -xzf - -C "$1"
}

if [ -n "$extract" ]; then
  mkdir -p "$extract"
  unpack "$extract"
  echo "Packages unpacked into $extract"
  exit 0
fi

if [ "$(id -u)" != 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    exec sudo sh "$0" ${components:+--components "$components"} ${domain:+--relay-domain "$domain"} $([ "$yes" = 1 ] && echo --yes)
  fi
  echo "Run the installer as root (with sudo)." >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
unpack "$tmp"

if command -v apt-get >/dev/null 2>&1; then
  kind=deb
elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v zypper >/dev/null 2>&1; then
  kind=rpm
else
  echo "This installer needs apt, dnf or zypper. The packages can be unpacked with --extract DIR." >&2
  exit 1
fi

# The payload holds server.deb, client.deb, relay.deb and the same as .rpm,
# for the parts built for this processor.
pkg() { [ -f "$tmp/$1.$kind" ] && echo "$tmp/$1.$kind" || true; }
has() { [ -n "$(pkg "$1")" ]; }

describe() {
  case "$1" in
    server) echo "Server: records the cameras, runs as a service" ;;
    client) echo "App: live view, playback, alarms and setup" ;;
    relay) echo "Relay: remote access without port forwarding (internet-facing server)" ;;
  esac
}

ask_tty() { [ -t 0 ] || [ -r /dev/tty ]; }

if [ -z "$components" ]; then
  defaults=""
  for c in server client; do has "$c" && defaults="$defaults $c"; done
  if [ "$yes" = 1 ] || ! ask_tty; then
    components=$defaults
  elif command -v whiptail >/dev/null 2>&1; then
    set --
    for c in server client relay; do
      has "$c" || continue
      state=OFF
      case " $defaults " in *" $c "*) state=ON ;; esac
      set -- "$@" "$c" "$(describe "$c")" "$state"
    done
    components=$(whiptail --title "Amax VMS $VERSION" --checklist \
      "Choose what to install on this computer (space ticks, enter goes on):" 15 78 4 "$@" \
      3>&1 1>&2 2>&3 </dev/tty) || { echo "Nothing installed."; exit 1; }
    components=$(echo "$components" | tr -d '"')
  else
    echo "Amax VMS $VERSION: choose what to install on this computer."
    components=""
    for c in server client relay; do
      has "$c" || continue
      def=n
      case " $defaults " in *" $c "*) def=y ;; esac
      printf '  %s? [%s] ' "$(describe "$c")" "$([ $def = y ] && echo Y/n || echo y/N)"
      read -r a </dev/tty || a=""
      [ -z "$a" ] && a=$def
      case "$a" in [yY]*) components="$components $c" ;; esac
    done
  fi
fi
components=$(echo "$components" | tr ',' ' ')
[ -n "$(echo "$components" | tr -d ' ')" ] || { echo "Nothing chosen, nothing installed."; exit 0; }

files=""
for c in $components; do
  case "$c" in server|client|relay) ;; *) echo "Unknown part $c: use server, client or relay." >&2; exit 2 ;; esac
  f=$(pkg "$c")
  if [ -z "$f" ]; then
    echo "This installer has no $c for this computer." >&2
    exit 1
  fi
  files="$files $f"
done

case " $components " in
  *" relay "*)
    if [ -z "$domain" ] && [ "$yes" != 1 ] && [ ! -f /etc/amaxrelay/relay.conf ] && ask_tty; then
      if command -v whiptail >/dev/null 2>&1; then
        domain=$(whiptail --title "Amax VMS relay" --inputbox \
          "The relay's domain name, pointing at this server (port 443 must reach it). Leave empty to set it later." \
          10 78 3>&1 1>&2 2>&3 </dev/tty) || domain=""
      else
        printf "The relay's domain name (empty to set it later): "
        read -r domain </dev/tty || domain=""
      fi
    fi
    ;;
esac

# The relay's package reads its domain from here when it is installed.
if [ -n "$domain" ]; then
  mkdir -p /etc/amaxrelay
  echo "AMAXRELAY_DOMAIN=$domain" > /etc/amaxrelay/relay.conf
fi

echo "Installing:$components"
case "$kind" in
  deb) apt-get install -y $files ;;
  rpm)
    if command -v dnf >/dev/null 2>&1; then dnf install -y $files
    elif command -v yum >/dev/null 2>&1; then yum install -y $files
    else zypper --non-interactive install --allow-unsigned-rpm $files
    fi
    ;;
esac

if [ -n "$domain" ] && [ -d /run/systemd/system ]; then
  systemctl enable --now amaxrelay || true
fi

echo
echo "Amax VMS $VERSION is installed."
case " $components " in
  *" server "*)
    echo "- The server runs as the amaxvms service. Set it up from the Amax VMS app:"
    echo "  on this computer it needs nothing more; on another computer it asks for"
    echo "  the setup code, which \"sudo amaxvms setup-code\" shows."
    ;;
esac
case " $components " in
  *" client "*) echo "- Open Amax VMS from your applications menu, or run amaxvms-client." ;;
esac
case " $components " in
  *" relay "*)
    if [ -n "$domain" ]; then
      echo "- The relay runs for $domain. Servers join it with the key in /etc/amaxrelay/key."
    else
      echo "- The relay waits for its domain: put AMAXRELAY_DOMAIN=your.domain in"
      echo "  /etc/amaxrelay/relay.conf, then run: sudo systemctl enable --now amaxrelay"
    fi
    ;;
esac
exit 0
__PAYLOAD_BELOW__

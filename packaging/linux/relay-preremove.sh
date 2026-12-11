#!/bin/sh
# Stops the relay when the package is removed (not on an upgrade). Its key
# and settings in /etc/amaxrelay are kept.
case "$1" in
  remove|purge|0)
    if [ -d /run/systemd/system ]; then
      systemctl disable --now amaxrelay 2>/dev/null || true
    fi
    ;;
esac
exit 0

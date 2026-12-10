#!/bin/sh
# Removes the service when the package is removed (not on an upgrade). The
# data in /var/lib/amaxvms, with recordings, is kept.
set -e
case "$1" in
  remove|purge|0)
    if [ -f /etc/systemd/system/amaxvms.service ]; then
      /opt/amaxvms/amaxvms uninstall || true
    fi
    ;;
esac
exit 0

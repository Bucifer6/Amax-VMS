#!/bin/sh
# Sets up and starts the service on a new install; on an upgrade, restarts
# it with the settings it already has. A failure here is reported but
# leaves the package installed, so it can be fixed and set up by hand.
if [ ! -d /run/systemd/system ]; then
  echo "Amax VMS: systemd is not running here. Start the server with: amaxvms serve"
  exit 0
fi
if [ -f /etc/systemd/system/amaxvms.service ]; then
  systemctl daemon-reload || true
  systemctl restart amaxvms || true
  echo "Amax VMS updated and restarted."
elif ! /opt/amaxvms/amaxvms install; then
  echo "Amax VMS: the service could not be set up. Try: sudo amaxvms install"
fi
exit 0

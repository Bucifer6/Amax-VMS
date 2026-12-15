#!/bin/sh
# Sets up and starts the service. On an upgrade, install keeps the
# service's settings (data and recordings folders, address, retention)
# and brings the service's definition up to date. Should that fail, the
# service is restarted as it was. A failure here is reported but leaves
# the package installed, so it can be fixed and set up by hand.
if [ ! -d /run/systemd/system ]; then
  echo "Amax VMS: systemd is not running here. Start the server with: amaxvms serve"
  exit 0
fi
if ! /opt/amaxvms/amaxvms install; then
  if [ -f /etc/systemd/system/amaxvms.service ]; then
    systemctl daemon-reload || true
    systemctl restart amaxvms || true
    echo "Amax VMS: the service could not be updated, so it was restarted as it was. Try: sudo amaxvms install"
  else
    echo "Amax VMS: the service could not be set up. Try: sudo amaxvms install"
  fi
fi
exit 0

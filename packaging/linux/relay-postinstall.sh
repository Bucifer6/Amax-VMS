#!/bin/sh
# Makes the join key servers need, once, and restarts the relay on an
# upgrade. A new relay waits for its domain in /etc/amaxrelay/relay.conf.
mkdir -p /etc/amaxrelay
if [ ! -s /etc/amaxrelay/key ]; then
  (umask 077 && /usr/bin/amaxrelay new-key > /etc/amaxrelay/key)
fi
[ -d /run/systemd/system ] && systemctl daemon-reload || true
if [ -f /etc/amaxrelay/relay.conf ]; then
  systemctl try-restart amaxrelay 2>/dev/null || true
else
  echo "Amax VMS relay installed. Set its domain and start it:"
  echo "  echo AMAXRELAY_DOMAIN=relay.example.com | sudo tee /etc/amaxrelay/relay.conf"
  echo "  sudo systemctl enable --now amaxrelay"
  echo "Servers join with the key in /etc/amaxrelay/key."
fi
exit 0

import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// A symbol to put on a map: its label, icon and usual colour.
typedef MapSymbol = (String label, IconData icon, Color color);

const _fire = Color(0xFFC62828);
const _safety = Color(0xFF2E7D32);
const _security = Color(0xFF1F5FAD);
const _building = Color(0xFF37474F);

/// Symbols in groups, as the picker shows them.
final mapSymbolGroups = <String, Map<String, MapSymbol>>{
  'Fire': {
    for (final k in ['fire', 'smoke', 'heat', 'call_point', 'sprinkler'])
      k: (pointKinds[k]!.$1, pointKinds[k]!.$2, _fire),
    'sounder': ('Sounder', Icons.campaign, _fire),
    'extinguisher': ('Extinguisher', Icons.fire_extinguisher, _fire),
    'hydrant': ('Hydrant', Icons.fire_hydrant_alt, _fire),
    'fire_panel': ('Fire panel', Icons.electrical_services, _fire),
  },
  'Security': {
    for (final k in ['intruder', 'pir', 'contact', 'panic', 'tamper'])
      k: (pointKinds[k]!.$1, pointKinds[k]!.$2, _security),
    'door': ('Door', Icons.door_front_door, _security),
    'reader': ('Card reader', Icons.contactless, _security),
    'keypad': ('Keypad', Icons.dialpad, _security),
    'siren': ('Siren', Icons.notifications_active, _security),
    'gate': ('Gate or barrier', Icons.fence, _security),
    'alarm_panel': ('Alarm panel', Icons.lock, _security),
  },
  'Safety': {
    'exit': ('Exit', Icons.exit_to_app, _safety),
    'fire_exit': ('Fire exit', Icons.directions_run, _safety),
    'assembly': ('Assembly point', Icons.groups, _safety),
    'first_aid': ('First aid', Icons.medical_services, _safety),
    'sos': ('Emergency phone', Icons.sos, _safety),
  },
  'Building': {
    'stairs': ('Stairs', Icons.stairs, _building),
    'lift': ('Lift', Icons.elevator, _building),
    'wc': ('Toilets', Icons.wc, _building),
    'parking': ('Parking', Icons.local_parking, _building),
    'room': ('Room', Icons.meeting_room, _building),
    'garage': ('Garage', Icons.garage, _building),
    'power': ('Power', Icons.electric_bolt, _building),
    'network': ('Network', Icons.router, _building),
    'server': ('Server room', Icons.dns, _building),
    'light': ('Light', Icons.lightbulb, _building),
    'info': ('Information', Icons.info_outline, _building),
    'warning': ('Warning', Icons.warning_amber, _building),
    'fault': (pointKinds['fault']!.$1, pointKinds['fault']!.$2, _building),
    'technical': (
      pointKinds['technical']!.$1,
      pointKinds['technical']!.$2,
      _building,
    ),
    'other': ('Other', Icons.notification_important, _building),
  },
};

/// Looks a symbol up by name; unknown names get a plain marker.
MapSymbol mapSymbol(String name) {
  for (final g in mapSymbolGroups.values) {
    final s = g[name];
    if (s != null) return s;
  }
  return ('Marker', Icons.place, _building);
}

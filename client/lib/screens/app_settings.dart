import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../state/app_prefs.dart';
import '../state/data_saver.dart';
import '../state/desktop_notices.dart';
import '../state/overlays.dart';
import '../state/tile_fit.dart';
import '../ui/theme.dart';
import '../video/live_engine.dart';
import '../windows/monitors.dart' show monitorsSupported;

/// The tabs of App settings, in order.
enum AppSettingsTab {
  general('General', Icons.tune),
  video('Video', Icons.videocam_outlined),
  display('Display', Icons.palette_outlined),
  notifications('Notifications', Icons.notifications_outlined),
  security('Security', Icons.lock_outline);

  const AppSettingsTab(this.title, this.icon);
  final String title;
  final IconData icon;
}

/// What the Security tab offers: the signed-in user's own account on the
/// server, which the account menu offered before. Each is null when the
/// server or sign-in doesn't offer it.
class AppSecurity {
  const AppSecurity({
    this.changePassword,
    this.twoFactor,
    this.twoFactorOn,
    this.endOtherSessions,
    this.serverName,
  });

  final Future<void> Function(BuildContext context)? changePassword;
  final Future<void> Function(BuildContext context)? twoFactor;

  /// Whether two-factor sign-in is on now.
  final bool Function()? twoFactorOn;
  final Future<void> Function(BuildContext context)? endOtherSessions;

  /// The server these apply to, with several signed in; null with one.
  final String? serverName;
}

/// What the main menu, the account menu and the command palette call App
/// settings: on a computer, "(this computer)".
String get appSettingsTitle => monitorsSupported
    ? 'App settings (this computer)'
    : 'App settings (this device)';

/// Opens App settings: a window over the app on a wide screen, a page of
/// its own on a phone. Every setting is kept on this device and changes at
/// once; nothing is sent to a server.
Future<void> showAppSettings(
  BuildContext context, {
  required ThemeChoice theme,
  AppSecurity security = const AppSecurity(),
  VoidCallback? onEventPrefs,
  AppSettingsTab tab = AppSettingsTab.general,
}) {
  final page = AppSettingsPage(
    theme: theme,
    security: security,
    onEventPrefs: onEventPrefs,
    initialTab: tab,
  );
  final size = MediaQuery.sizeOf(context);
  if (size.width < 700 || size.height < 500) {
    return Navigator.of(context).push(
      MaterialPageRoute<void>(fullscreenDialog: true, builder: (_) => page),
    );
  }
  final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
  return showDialog<void>(
    context: context,
    animationStyle: still ? AnimationStyle.noAnimation : null,
    builder: (context) => Dialog(
      clipBehavior: Clip.antiAlias,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 760, maxHeight: 680),
        child: page,
      ),
    ),
  );
}

/// App settings: how this app works on this device, by tab.
class AppSettingsPage extends StatelessWidget {
  const AppSettingsPage({
    super.key,
    required this.theme,
    this.security = const AppSecurity(),
    this.onEventPrefs,
    this.initialTab = AppSettingsTab.general,
  });

  final ThemeChoice theme;
  final AppSecurity security;

  /// Opens "Events I see", where events are set to Sound or Pop up.
  final VoidCallback? onEventPrefs;
  final AppSettingsTab initialTab;

  @override
  Widget build(BuildContext context) {
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    return DefaultTabController(
      length: AppSettingsTab.values.length,
      initialIndex: initialTab.index,
      animationDuration: still ? Duration.zero : null,
      child: Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          title: Text(appSettingsTitle),
          actions: [
            IconButton(
              tooltip: 'Close',
              icon: const Icon(Icons.close),
              onPressed: () => Navigator.of(context).maybePop(),
            ),
          ],
          bottom: TabBar(
            isScrollable: true,
            tabAlignment: TabAlignment.start,
            tabs: [
              for (final t in AppSettingsTab.values)
                Tab(icon: Icon(t.icon), text: t.title),
            ],
          ),
        ),
        body: TabBarView(
          physics: still ? const NeverScrollableScrollPhysics() : null,
          children: [
            const _GeneralTab(),
            const _VideoTab(),
            _DisplayTab(theme: theme),
            _NotificationsTab(onEventPrefs: onEventPrefs),
            _SecurityTab(security: security),
          ],
        ),
      ),
    );
  }
}

/// A tab's settings, in a list that scrolls with large text.
class _TabList extends StatelessWidget {
  const _TabList({required this.children});

  final List<Widget> children;

  @override
  Widget build(BuildContext context) => ListView(
    padding: const EdgeInsets.symmetric(vertical: 8),
    children: children,
  );
}

/// A group's heading within a tab, read as a heading.
class _Heading extends StatelessWidget {
  const _Heading(this.text);

  final String text;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(16, 16, 16, 4),
    child: Semantics(
      header: true,
      child: Text(
        text,
        style: Theme.of(context).textTheme.titleSmall
            ?.copyWith(color: Theme.of(context).colorScheme.primary),
      ),
    ),
  );
}

/// A line of help under a group.
class _Note extends StatelessWidget {
  const _Note(this.text, {this.icon});

  final String text;
  final IconData? icon;

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (icon != null) ...[
            Icon(icon, size: 18, color: style?.color),
            const SizedBox(width: 8),
          ],
          Expanded(child: Text(text, style: style)),
        ],
      ),
    );
  }
}

class _GeneralTab extends StatelessWidget {
  const _GeneralTab();

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: appPrefs,
    builder: (context, _) => _TabList(
      children: [
        const _Heading('Language'),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
          child: InputDecorator(
            decoration: const InputDecoration(
              labelText: 'Language',
              helperText: 'More languages later',
              enabled: false,
              border: OutlineInputBorder(),
            ),
            child: Text(
              'English (UK)',
              style: TextStyle(color: Theme.of(context).disabledColor),
            ),
          ),
        ),
        const _Heading('Open at start'),
        RadioGroup<StartPage>(
          groupValue: appPrefs.startPage,
          onChanged: (v) {
            if (v != null) appPrefs.setStartPage(v);
          },
          child: Column(
            children: [
              for (final s in StartPage.values)
                RadioListTile<StartPage>(value: s, title: Text(s.label)),
            ],
          ),
        ),
        if (monitorsSupported) ...[
          const _Heading('Main window'),
          SwitchListTile(
            title: const Text('Remember window size and position'),
            subtitle: const Text(
              'The main window opens where you left it, at the same size.',
            ),
            value: appPrefs.rememberWindow,
            onChanged: appPrefs.setRememberWindow,
          ),
          SwitchListTile(
            title: const Text('Start in full screen'),
            subtitle: const Text(
              'F11, Esc or Leave full screen in the menu goes back to a '
              'window.',
            ),
            value: appPrefs.startFullScreen,
            onChanged: appPrefs.setStartFullScreen,
          ),
        ],
        const _Heading('Camera tours'),
        const _TourSeconds(),
        const _Heading('Servers'),
        SwitchListTile(
          title: const Text('Tell me about new servers on this network'),
          subtitle: const Text(
            'Looks once an hour while you are signed in, and every 5 '
            'minutes while Site servers is open. Each server is told about '
            'once.',
          ),
          value: appPrefs.newServerNotices,
          onChanged: appPrefs.setNewServerNotices,
        ),
      ],
    ),
  );
}

/// "Seconds per camera for new tours", 3 to 600. Saved while it is a
/// number in range; otherwise it says what is wrong and keeps the last
/// good one.
class _TourSeconds extends StatefulWidget {
  const _TourSeconds();

  @override
  State<_TourSeconds> createState() => _TourSecondsState();
}

class _TourSecondsState extends State<_TourSeconds> {
  late final _text = TextEditingController(text: '${appPrefs.tourSeconds}');
  String? _error;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  void _changed(String s) {
    final n = int.tryParse(s.trim());
    final ok =
        n != null &&
        n >= AppPrefs.leastTourSeconds &&
        n <= AppPrefs.mostTourSeconds;
    setState(
      () => _error = ok
          ? null
          : 'Use ${AppPrefs.leastTourSeconds} to '
                '${AppPrefs.mostTourSeconds} seconds.',
    );
    if (ok) appPrefs.setTourSeconds(n);
  }

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
    child: TextField(
      key: const Key('tour-seconds'),
      controller: _text,
      keyboardType: TextInputType.number,
      inputFormatters: [FilteringTextInputFormatter.digitsOnly],
      decoration: InputDecoration(
        labelText: 'Seconds per camera for new tours',
        suffixText: 'seconds',
        helperText:
            '${AppPrefs.leastTourSeconds} to ${AppPrefs.mostTourSeconds}. '
            'Tours already set keep their own time.',
        helperMaxLines: 3,
        errorText: _error,
        border: const OutlineInputBorder(),
      ),
      onChanged: _changed,
    ),
  );
}

class _VideoTab extends StatelessWidget {
  const _VideoTab();

  static const _engineAbout = {
    LiveEngine.automatic:
        'The media player on Windows. Elsewhere WebRTC, switching to the '
        'media player if no picture shows.',
    LiveEngine.webrtc:
        'Lowest delay. Needed for remote viewing through the relay.',
    LiveEngine.player:
        'The player that plays recordings, over the server\'s secure RTSP '
        'port (8322). Desktop apps on the site network only.',
  };

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([
      appPrefs,
      dataSaver,
      LiveEngineChoice.instance,
    ]),
    builder: (context, _) => _TabList(
      children: [
        const _Heading('Live video engine'),
        RadioGroup<LiveEngine>(
          groupValue: LiveEngineChoice.instance.value,
          onChanged: (v) {
            if (v != null) LiveEngineChoice.instance.set(v);
          },
          child: Column(
            children: [
              for (final e in LiveEngine.values)
                RadioListTile<LiveEngine>(
                  value: e,
                  title: Text(e.label),
                  subtitle: Text(_engineAbout[e]!),
                ),
            ],
          ),
        ),
        const _Heading('Save data'),
        SwitchListTile(
          title: const Text('Save data'),
          subtitle: const Text(
            'Live video uses each camera\'s small stream, even full screen: '
            'for mobile data or a slow connection.',
          ),
          value: dataSaver.value,
          onChanged: dataSaver.set,
        ),
        const _Heading('Most live video at once'),
        RadioGroup<LiveCap>(
          groupValue: appPrefs.liveCap,
          onChanged: (v) {
            if (v != null) appPrefs.setLiveCap(v);
          },
          child: Column(
            children: [
              for (final c in LiveCap.values)
                RadioListTile<LiveCap>(
                  value: c,
                  title: Text(c.label),
                  subtitle: switch (c) {
                    LiveCap.automatic => const Text(
                      'Each tile plays the stream that suits its size.',
                    ),
                    LiveCap.small => const Text(
                      'Every tile plays its small stream, even on its own.',
                    ),
                    _ => null,
                  },
                ),
            ],
          ),
        ),
        const _Note(
          'Over the limit, tiles play their small stream and show the speed '
          'icon with "Small stream". A tile on its own or enlarged gets its '
          'best stream first. Sizes are worked out from each stream\'s '
          'picture size. Each window has a limit of its own: a window '
          'already open keeps the one it had until you open it again.',
          icon: Icons.speed,
        ),
      ],
    ),
  );
}

class _DisplayTab extends StatelessWidget {
  const _DisplayTab({required this.theme});

  final ThemeChoice theme;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([theme, tileFit, OverlayPrefs.instance]),
    builder: (context, _) => _TabList(
      children: [
        const _Heading('Theme'),
        RadioGroup<ThemeLook>(
          groupValue: theme.value,
          onChanged: (v) {
            if (v != null) theme.set(v);
          },
          child: Column(
            children: [
              for (final l in ThemeLook.values)
                RadioListTile<ThemeLook>(value: l, title: Text(l.label)),
            ],
          ),
        ),
        const _Heading('Live tiles'),
        RadioGroup<bool>(
          groupValue: tileFit.value,
          onChanged: (v) {
            if (v != null) tileFit.set(v);
          },
          child: Column(
            children: [
              for (final (fill, about) in const [
                (
                  false,
                  'Nothing is cut off. Pictures that don\'t match the '
                      'tile\'s shape have black bars.',
                ),
                (
                  true,
                  'No black bars. The edges of the picture that don\'t fit '
                      'are cut off.',
                ),
              ])
                RadioListTile<bool>(
                  value: fill,
                  title: Text(TileFit.label(fill)),
                  subtitle: Text(about),
                ),
            ],
          ),
        ),
        const _Note(
          'A tile can choose otherwise from its menu. An enlarged tile '
          'always shows the whole picture.',
        ),
        const _Heading('Analytics'),
        SwitchListTile(
          title: const Text('Show analytics outlines'),
          subtitle: const Text(
            'Outlines people, vehicles and movement the server\'s analytics '
            'find, on live video. Each tile can still turn its own on or off.',
          ),
          value: OverlayPrefs.instance.boxes,
          onChanged: OverlayPrefs.instance.setBoxes,
        ),
      ],
    ),
  );
}

class _NotificationsTab extends StatelessWidget {
  const _NotificationsTab({this.onEventPrefs});

  final VoidCallback? onEventPrefs;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: appPrefs,
    builder: (context, _) => _TabList(
      children: [
        if (desktopNoticesSupported)
          SwitchListTile(
            title: const Text(
              'Show desktop notifications when ${AppBrand.name} is minimised or '
              'behind other windows',
            ),
            subtitle: const Text(
              'For events set to Sound or Pop up. Each shows the camera, the '
              'event and the time, with Open, and may show on the lock '
              'screen. None while you work in another ${AppBrand.name} window. They '
              'go when you sign out.',
            ),
            value: appPrefs.desktopNotices,
            onChanged: appPrefs.setDesktopNotices,
          )
        else
          const _Note(
            'Desktop notifications are for computers.',
            icon: Icons.info_outline,
          ),
        SwitchListTile(
          title: const Text('Play the alert sound'),
          subtitle: const Text(
            'For events set to Sound or Pop up, and rules that ask for one.',
          ),
          value: appPrefs.alertSound,
          onChanged: appPrefs.setAlertSound,
        ),
        SwitchListTile(
          title: const Text('Remind me about unacknowledged alarms'),
          subtitle: const Text(
            'Sounds and shows "not acknowledged after ..." each time an '
            'alarm nobody has acknowledged escalates. Off, they still wait '
            'on the Alarms page. On this device only.',
          ),
          value: appPrefs.alarmReminders,
          onChanged: appPrefs.setAlarmReminders,
        ),
        if (onEventPrefs != null)
          ListTile(
            leading: const Icon(Icons.tune),
            title: const Text('Events I see'),
            subtitle: const Text(
              'Choose which events show, sound or pop up. Kept on the '
              'server, for every device you use.',
            ),
            trailing: const Icon(Icons.chevron_right),
            onTap: onEventPrefs,
          ),
      ],
    ),
  );
}

class _SecurityTab extends StatefulWidget {
  const _SecurityTab({required this.security});

  final AppSecurity security;

  @override
  State<_SecurityTab> createState() => _SecurityTabState();
}

class _SecurityTabState extends State<_SecurityTab> {
  @override
  Widget build(BuildContext context) {
    final s = widget.security;
    final where = s.serverName == null ? '' : ' on ${s.serverName}';
    final on = s.twoFactorOn?.call() ?? false;
    final any =
        s.changePassword != null ||
        s.twoFactor != null ||
        s.endOtherSessions != null;
    return _TabList(
      children: [
        if (s.serverName != null) _Note('Your account on ${s.serverName}.'),
        if (s.changePassword case final change?)
          ListTile(
            leading: const Icon(Icons.password),
            title: const Text('Change my password'),
            trailing: const Icon(Icons.chevron_right),
            onTap: () => change(context),
          ),
        if (s.twoFactor case final twoFactor?)
          ListTile(
            leading: Icon(on ? Icons.verified_user : Icons.shield_outlined),
            title: const Text('Two-factor sign-in'),
            subtitle: Text(
              on
                  ? 'On: signing in needs a code from your app.'
                  : 'Off: a password alone signs in.',
            ),
            trailing: const Icon(Icons.chevron_right),
            onTap: () async {
              await twoFactor(context);
              if (mounted) setState(() {});
            },
          ),
        if (s.endOtherSessions case final end?)
          ListTile(
            leading: const Icon(Icons.logout),
            title: const Text('Sign out everywhere else'),
            subtitle: Text('Every other app and device signed in$where.'),
            trailing: const Icon(Icons.chevron_right),
            onTap: () => end(context),
          ),
        if (!any)
          const _Note(
            'This sign-in has nothing to change here.',
            icon: Icons.info_outline,
          ),
        const _Note(
          '${AppBrand.name} never stores your password, so there is no automatic '
          'sign-in.',
          icon: Icons.lock_outline,
        ),
      ],
    );
  }
}

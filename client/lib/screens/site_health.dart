import 'package:material_ui/material_ui.dart';

import '../api/health.dart' show HealthLevel;
import '../state/health.dart';
import '../state/site_health.dart';
import '../ui/theme.dart';
import 'health.dart' show healthColor, healthIcon;

/// A server's state icon on the Site servers list; each state has its own
/// shape, so it reads without colour too.
IconData siteStatusIcon(SiteState state) => switch (state) {
  SiteState.working => healthIcon(HealthLevel.ok),
  SiteState.warnings => healthIcon(HealthLevel.warning),
  SiteState.critical => healthIcon(HealthLevel.critical),
  SiteState.notAnswering => Icons.cloud_off,
  SiteState.unknown => Icons.help,
  SiteState.older => Icons.update,
  SiteState.checking => Icons.monitor_heart_outlined,
  SiteState.viewer => Icons.visibility_outlined,
  SiteState.signedOut => Icons.logout,
};

/// The colour of [status]: the health colours, or the offline grey when
/// it says nothing about the server's health.
Color siteStatusColor(BuildContext context, SiteStatus status) {
  final level = status.level;
  return level == null
      ? StateColors.read(context).offline
      : healthColor(context, level);
}

/// A server's state as an icon and a word in its colour, with the detail
/// in a tooltip. Screen readers hear "Status: 2 warnings".
class SiteStatusLabel extends StatelessWidget {
  const SiteStatusLabel({super.key, required this.status});

  final SiteStatus status;

  @override
  Widget build(BuildContext context) {
    final color = siteStatusColor(context, status);
    final label = Semantics(
      label: 'Status: ${status.word}',
      excludeSemantics: true,
      child: Wrap(
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: 6,
        children: [
          Icon(siteStatusIcon(status.state), size: 18, color: color),
          Text(
            status.word,
            style: Theme.of(context).textTheme.labelLarge
                ?.copyWith(color: color, fontWeight: FontWeight.bold),
          ),
        ],
      ),
    );
    return status.detail.isEmpty
        ? label
        : Tooltip(message: status.detail, child: label);
  }
}

/// The top bar's health pill when the app shows several servers: every
/// server added up, as an icon and words in the worst server's colour.
/// It shows only the most serious part, "3 servers · 1 critical", and
/// at large text sizes only that part, "1 critical", so it fits the bar;
/// the tooltip and screen readers get everything ("3 servers, 1
/// critical, 1 not answering, 3 warnings"). Tapping it opens the Site
/// servers list.
class SiteHealthIndicator extends StatelessWidget {
  const SiteHealthIndicator({
    super.key,
    required this.watches,
    required this.onTap,
    this.signedOut = const [],
    this.compact = false,
  });

  /// One for each server the user can check.
  final List<HealthWatch> watches;
  final VoidCallback onTap;

  /// The names of the site's servers the app is not signed in to.
  final List<String> signedOut;

  /// Only the icon and a count, for narrow top bars; the words stay in
  /// the tooltip and for screen readers.
  final bool compact;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge(watches),
    builder: (context, _) {
      final total = siteTotal(watches, signedOut: signedOut.length);
      final level = total.level;
      final color = level == null
          ? StateColors.read(context).offline
          : healthColor(context, level);
      final icon = level == null
          ? (total.checking > 0 ? Icons.monitor_heart_outlined : Icons.help)
          : healthIcon(level);
      final spoken = total.text.replaceAll(' · ', ', ');
      final names = signedOut.isEmpty
          ? ''
          : '\nNot signed in to ${signedOut.join(', ')}.';
      // Large text has room for the most serious part only.
      final large = MediaQuery.textScalerOf(context).scale(10) > 13;
      final shown = compact
          ? '${total.count}'
          : large
          ? total.worst
          : total.short;
      return Tooltip(
        message: 'System health of every server: $spoken$names',
        child: Semantics(
          button: true,
          label: 'System health: $spoken',
          hint: 'Opens the site servers',
          excludeSemantics: true,
          child: InkWell(
            key: const ValueKey('site health indicator'),
            borderRadius: BorderRadius.circular(20),
            onTap: onTap,
            child: Container(
              margin: const EdgeInsets.symmetric(horizontal: 6),
              padding: EdgeInsets.symmetric(
                horizontal: compact ? 8 : 12,
                vertical: 6,
              ),
              decoration: BoxDecoration(
                color: statusTint(color),
                borderRadius: BorderRadius.circular(Corners.pill),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(icon, size: 16, color: color),
                  if (!compact || total.count > 0) ...[
                    const SizedBox(width: 6),
                    Text(
                      shown,
                      maxLines: 1,
                      softWrap: false,
                      style: Theme.of(context).textTheme.labelLarge
                          ?.copyWith(color: color, fontWeight: FontWeight.bold),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      );
    },
  );
}

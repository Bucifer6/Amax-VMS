import 'package:material_ui/material_ui.dart';

import 'brand.dart';
import 'command_palette.dart';
import 'keyboard.dart';

/// The main menu's groups, in the order they are listed.
enum MenuGroup {
  view('View'),
  search('Search'),
  export('Export'),
  manage('Manage'),
  help('Help');

  const MenuGroup(this.title);
  final String title;
}

/// One thing the main menu opens: a page, a search, a window or a dialog.
class MenuEntry {
  const MenuEntry({
    required this.group,
    required this.icon,
    required this.label,
    required this.run,
    this.detail = '',
    this.open = false,
    this.command,
    this.keywords = '',
    this.keys = const [],
  });

  final MenuGroup group;
  final IconData icon;

  /// What it is called in the menu, such as "System health".
  final String label;

  /// A second line, such as "3 waiting" for Alarms.
  final String detail;

  /// Whether it is the page open now, marked "Open now".
  final bool open;

  /// What the command palette calls it, such as "Open system health";
  /// null leaves it out of the palette (pages, which the palette offers
  /// as "Go to").
  final String? command;

  /// More words the palette finds it by.
  final String keywords;

  /// The key combination that does the same, such as ['?'].
  final List<String> keys;
  final VoidCallback run;
}

/// The menu's entries as command palette commands, under their group's
/// name (View's under Views, with the saved views).
List<PaletteCommand> menuCommands(List<MenuEntry> entries) => [
  for (final e in entries)
    if (e.command case final label?)
      PaletteCommand(
        // "Open view in new window" goes with the saved views.
        group: e.group == MenuGroup.view ? 'Views' : e.group.title,
        label: label,
        detail: e.detail,
        icon: e.icon,
        keys: e.keys,
        keywords: '${e.label} ${e.keywords}',
        run: e.run,
      ),
];

/// Opens the main menu as a drawer from the left, over the content.
/// Escape, a click outside it or its close button closes it. The entry
/// picked runs once the menu has closed.
Future<void> showMainMenu(BuildContext context, List<MenuEntry> entries) async {
  final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
  final picked = await showGeneralDialog<MenuEntry>(
    context: context,
    barrierDismissible: true,
    barrierLabel: 'Close the menu',
    barrierColor: Colors.black54,
    transitionDuration: still
        ? Duration.zero
        : const Duration(milliseconds: 200),
    pageBuilder: (context, _, _) => Align(
      alignment: AlignmentDirectional.centerStart,
      child: MainMenuDrawer(entries: entries),
    ),
    transitionBuilder: (context, animation, _, child) => SlideTransition(
      position: Tween(
        begin: const Offset(-1, 0),
        end: Offset.zero,
      ).animate(CurvedAnimation(parent: animation, curve: Curves.easeOutCubic)),
      child: child,
    ),
  );
  picked?.run();
}

/// Opens the main menu as a sheet from the bottom, for phones: the More
/// button of the bottom bar. With reduced motion it shows at once rather
/// than sliding up.
Future<void> showMoreSheet(
  BuildContext context,
  List<MenuEntry> entries,
) async {
  final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
  final picked = await showModalBottomSheet<MenuEntry>(
    context: context,
    showDragHandle: true,
    isScrollControlled: true,
    sheetAnimationStyle: still ? AnimationStyle.noAnimation : null,
    builder: (context) => ConstrainedBox(
      constraints: BoxConstraints(
        maxHeight: MediaQuery.sizeOf(context).height * 0.85,
      ),
      child: SafeArea(
        child: MainMenuList(
          entries: entries,
          onPick: (e) => Navigator.pop(context, e),
        ),
      ),
    ),
  );
  picked?.run();
}

/// The main menu as a drawer: a heading with a close button, then the
/// groups.
class MainMenuDrawer extends StatelessWidget {
  const MainMenuDrawer({super.key, required this.entries});

  final List<MenuEntry> entries;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Drawer(
      semanticLabel: 'Main menu',
      child: SafeArea(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsetsDirectional.fromSTEB(16, 8, 4, 8),
              child: Row(
                children: [
                  const AppLogo(height: 32, showName: false),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Semantics(
                      header: true,
                      child: Text('Menu', style: theme.textTheme.titleLarge),
                    ),
                  ),
                  IconButton(
                    tooltip: 'Close the menu',
                    icon: const Icon(Icons.close),
                    onPressed: () => Navigator.pop(context),
                  ),
                ],
              ),
            ),
            const Divider(height: 1),
            Expanded(
              child: MainMenuList(
                entries: entries,
                autofocus: true,
                onPick: (e) => Navigator.pop(context, e),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The menu's entries under their group headings, each an icon and a
/// word, the page open now marked "Open now".
class MainMenuList extends StatelessWidget {
  const MainMenuList({
    super.key,
    required this.entries,
    required this.onPick,
    this.autofocus = false,
  });

  final List<MenuEntry> entries;
  final ValueChanged<MenuEntry> onPick;

  /// Whether the first entry takes the keyboard, so arrow keys and Tab
  /// move through the menu.
  final bool autofocus;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    MenuEntry? first;
    if (autofocus) {
      for (final g in MenuGroup.values) {
        first ??= entries.where((e) => e.group == g).firstOrNull;
      }
    }
    // Built whole, not lazily: a few dozen entries at most, and each can
    // be reached with Tab and found by screen readers.
    return SingleChildScrollView(
      padding: const EdgeInsets.only(bottom: 12),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final g in MenuGroup.values)
            if (entries.where((e) => e.group == g).toList() case final list
                when list.isNotEmpty) ...[
              Padding(
                padding: const EdgeInsetsDirectional.fromSTEB(16, 16, 16, 4),
                child: Semantics(
                  header: true,
                  child: Text(
                    g.title.toUpperCase(),
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                      fontWeight: FontWeight.w700,
                      letterSpacing: 0.8,
                    ),
                  ),
                ),
              ),
              for (final e in list)
                _EntryTile(
                  entry: e,
                  autofocus: identical(e, first),
                  onTap: () => onPick(e),
                ),
            ],
        ],
      ),
    );
  }
}

class _EntryTile extends StatelessWidget {
  const _EntryTile({
    required this.entry,
    required this.onTap,
    this.autofocus = false,
  });

  final MenuEntry entry;
  final VoidCallback onTap;
  final bool autofocus;

  @override
  Widget build(BuildContext context) {
    final e = entry;
    final theme = Theme.of(context);
    return Semantics(
      label: [
        e.label,
        if (e.detail.isNotEmpty) e.detail,
        if (e.open) 'open now',
      ].join(', '),
      button: true,
      selected: e.open,
      onTap: onTap,
      excludeSemantics: true,
      child: ListTile(
        autofocus: autofocus,
        leading: Icon(e.icon),
        title: Text(e.label),
        subtitle: e.detail.isEmpty ? null : Text(e.detail),
        selected: e.open,
        trailing: e.open
            ? Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    Icons.check_circle,
                    size: 18,
                    color: theme.colorScheme.primary,
                  ),
                  const SizedBox(width: 6),
                  Text(
                    'Open now',
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: theme.colorScheme.primary,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ],
              )
            : e.keys.isEmpty
            ? null
            : KeyHint.of(e.keys),
        onTap: onTap,
      ),
    );
  }
}

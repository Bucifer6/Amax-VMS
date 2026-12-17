import 'package:material_ui/material_ui.dart';

/// Whether the page around a widget is the one in front. False for a page
/// the app keeps in place, hidden, while another page shows (see the
/// shell); true everywhere else, including pages opened over the app.
class PageShown extends InheritedWidget {
  const PageShown({super.key, required this.shown, required super.child});

  final bool shown;

  /// Whether the page around [context] is in front; true outside a page
  /// the shell keeps.
  static bool of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<PageShown>()?.shown ?? true;

  @override
  bool updateShouldNotify(PageShown old) => old.shown != shown;
}

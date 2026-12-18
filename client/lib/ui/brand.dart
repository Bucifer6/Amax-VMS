import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// The app's logo: its glass-lens mark and, unless [showName] is false,
/// its name beside it. [height] is the mark's size; the name is set to
/// match. [color] is for the name, where the logo sits on a fixed colour
/// rather than the page.
class AppLogo extends StatelessWidget {
  const AppLogo({
    super.key,
    this.height = 28,
    this.showName = true,
    this.color,
  });

  final double height;
  final bool showName;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final mark = Image.asset(
      AppBrand.mark,
      width: height,
      height: height,
      filterQuality: FilterQuality.medium,
      // Tests and odd builds without the asset still lay out.
      errorBuilder: (_, _, _) => SizedBox.square(dimension: height),
    );
    return Semantics(
      label: AppBrand.name,
      image: true,
      excludeSemantics: true,
      // The name scales down rather than overflow in a narrow space or
      // with large text.
      child: showName
          ? FittedBox(
              fit: BoxFit.scaleDown,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  mark,
                  SizedBox(width: height * 0.32),
                  Text(
                    AppBrand.name,
                    maxLines: 1,
                    softWrap: false,
                    style: TextStyle(
                      fontFamily: AmaxBrand.font,
                      fontSize: height * 0.62,
                      height: 1,
                      fontWeight: FontWeight.w700,
                      letterSpacing: -0.2,
                      color: color ?? Theme.of(context).colorScheme.onSurface,
                    ),
                  ),
                ],
              ),
            )
          : mark,
    );
  }
}

/// The words under the logo on the sign-in screen.
class AppTagline extends StatelessWidget {
  const AppTagline({super.key, this.color});

  final Color? color;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final dark = theme.brightness == Brightness.dark;
    final c = color ?? (dark ? AmaxBrand.accentLight : AmaxBrand.navy);
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          AppBrand.tagline.toUpperCase(),
          style: theme.textTheme.labelLarge?.copyWith(
            letterSpacing: 3,
            fontWeight: FontWeight.w600,
            color: c,
          ),
        ),
        const SizedBox(height: 8),
        Container(
          width: 40,
          height: 2,
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(1),
            gradient: const LinearGradient(
              colors: [Color(0xFF8CEBFF), Color(0xFF3D8BFF), Color(0xFF9A7BFF)],
            ),
          ),
        ),
      ],
    );
  }
}

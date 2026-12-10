import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// The Amax Projects logo, the gold-on-black oval from the Amax Portal.
class AmaxLogo extends StatelessWidget {
  const AmaxLogo({super.key, this.width = 72});

  final double width;

  @override
  Widget build(BuildContext context) => Semantics(
    label: 'Amax Projects',
    image: true,
    child: Image.asset(
      AmaxBrand.logo,
      width: width,
      filterQuality: FilterQuality.medium,
      // Tests and odd builds without the asset still lay out.
      errorBuilder: (_, _, _) => SizedBox(width: width, height: width / 2.1),
    ),
  );
}

/// "Amax VMS" under the logo on the sign-in screen.
class AmaxProductName extends StatelessWidget {
  const AmaxProductName({super.key});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final dark = theme.brightness == Brightness.dark;
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'VIDEO MANAGEMENT',
          style: theme.textTheme.labelLarge?.copyWith(
            letterSpacing: 3,
            fontWeight: FontWeight.w600,
            color: dark ? AmaxBrand.goldLight : AmaxBrand.goldDeep,
          ),
        ),
        const SizedBox(height: 8),
        Container(width: 40, height: 2, color: AmaxBrand.gold),
      ],
    );
  }
}

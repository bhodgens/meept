# 01-surface-kit (C6)

Own: ui/flutter_ui/lib/features/home/surface_kit.dart only.
Make SurfaceFilterStrip (fixed 220pt search at surface_kit.dart:435) and SurfaceTopbar (unsplittable pill Row at :181) responsive via LayoutBuilder: below ~420pt width the search field shrinks/stacks and pills wrap; SurfaceTopbarAction >=44pt tall on iOS (kIosTouchTarget) while desktop keeps current sizes. Desktop rendering at desktop widths must be identical (C5/C6).
Gate: test/features/ios/surface_kit_responsive_test.dart passes; existing surface_kit tests pass (test/features/home/, test/qa/shell_navigation_qa_test.dart).
Verify: dart format; flutter analyze; flutter test test/features/ios/surface_kit_responsive_test.dart; flutter test test/features/home/.

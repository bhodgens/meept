# 09-voice (C2/C3)

Own: ui/flutter_ui/lib/features/voice/voice_page.dart only.
Audit: non-scrollable Column body overflows 171px@390 right and 57px bottom@844x390; _VoiceAudioRow fixed Row and _VoiceStartRow 140pt controls overflow (voice_page.dart:555-636,694-764,841-930); 3/3 controls 40pt <44.
Fix: body scrolls (SingleChildScrollView/ListView); audio rows and start row wrap under ~420pt; controls >=44 on iOS; landscape short height scrolls. Desktop rendering unchanged at wide width.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_panel_layout_test.dart (voice group); existing voice widget tests green.

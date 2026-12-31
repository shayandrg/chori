import 'package:flutter_test/flutter_test.dart';

/// Frames drawn in one second on a 250 Hz screen. [onStep] runs every 4 ms.
Future<int> framesPerSecond(
  WidgetTester tester, {
  void Function(int step)? onStep,
}) async {
  var frames = 0;
  for (var i = 0; i < 250; i++) {
    onStep?.call(i);
    await tester.binding.delayed(const Duration(milliseconds: 4));
    if (!tester.binding.hasScheduledFrame) continue;
    frames++;
    await tester.pump();
  }
  return frames;
}

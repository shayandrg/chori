import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';

/// Ticks 25 times a second instead of once per screen refresh.
///
/// Every frame draws the whole window again, glass included, so at 280 Hz one
/// small spinner keeps a processor core busy. Use it for motion that can last.
class SlowTicker extends Ticker {
  SlowTicker(super.onTick);

  static const interval = Duration(milliseconds: 40);

  Timer? _wait;

  @override
  void scheduleTick({bool rescheduling = false}) {
    _wait?.cancel();
    if (!rescheduling) {
      super.scheduleTick();
      return;
    }
    // Waiting for a shared beat lets several animations use the same frame.
    final now = SchedulerBinding.instance.currentFrameTimeStamp;
    final past = now.inMicroseconds % interval.inMicroseconds;
    _wait = Timer(interval - Duration(microseconds: past), () {
      if (shouldScheduleTick) super.scheduleTick();
    });
  }

  @override
  void unscheduleTick() {
    _wait?.cancel();
    super.unscheduleTick();
  }
}

/// [SingleTickerProviderStateMixin] with a [SlowTicker].
mixin SlowTickerProviderStateMixin<T extends StatefulWidget> on State<T>
    implements TickerProvider {
  SlowTicker? _ticker;
  ValueListenable<TickerModeData>? _mode;

  @override
  Ticker createTicker(TickerCallback onTick) {
    assert(_ticker == null);
    _ticker = SlowTicker(onTick);
    _followMode();
    return _ticker!;
  }

  void _followMode() {
    _mode?.removeListener(_applyMode);
    _mode = TickerMode.getValuesNotifier(context)..addListener(_applyMode);
    _applyMode();
  }

  void _applyMode() => _ticker!.muted = !_mode!.value.enabled;

  @override
  void activate() {
    super.activate();
    if (_ticker != null) _followMode();
  }

  @override
  void dispose() {
    _mode?.removeListener(_applyMode);
    super.dispose();
  }
}

/// Runs the endless animation of a spinner or progress bar on a [SlowTicker].
class SlowProgress extends StatefulWidget {
  const SlowProgress({super.key, required this.child});

  final ProgressIndicator child;

  @override
  State<SlowProgress> createState() => _SlowProgressState();
}

class _SlowProgressState extends State<SlowProgress>
    with SlowTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: widget.child is LinearProgressIndicator
        ? LinearProgressIndicator.defaultAnimationDuration
        : CircularProgressIndicator.defaultAnimationDuration,
  );

  @override
  void initState() {
    super.initState();
    _sync();
  }

  @override
  void didUpdateWidget(SlowProgress oldWidget) {
    super.didUpdateWidget(oldWidget);
    _sync();
  }

  void _sync() {
    final endless = widget.child.value == null;
    if (endless && !_controller.isAnimating) {
      _controller.repeat();
    } else if (!endless) {
      _controller.stop();
    }
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ProgressIndicatorTheme(
    data: ProgressIndicatorTheme.of(context).copyWith(controller: _controller),
    // The indicator runs its own ticker even when it is given a controller.
    child: TickerMode(enabled: false, child: widget.child),
  );
}

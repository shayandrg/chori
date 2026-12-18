#version 460 core
#include <flutter/runtime_effect.glsl>
precision highp float;

// Keep this small: on Windows it is compiled again on every launch, so each
// extra loop or branch delays the first frame.

uniform vec2 uSize;        // set by the engine
uniform vec4 uRect;        // left, top, width, height in physical pixels
uniform float uRadius;
uniform float uBevel;      // width of the curved edge
uniform float uBend;       // how far inward the outermost pixel looks
uniform float uZoom;       // magnification of the flat face
uniform float uDispersion; // color split on the curved edge
uniform float uLight;      // strength of the rim light
uniform vec4 uTint;
uniform sampler2D uBackdrop; // set by the engine

out vec4 fragColor;

void main() {
  vec2 p = FlutterFragCoord().xy;
  vec2 halfSize = uRect.zw * 0.5;
  vec2 c = p - uRect.xy - halfSize;

  // Distance to the rounded edge (negative inside) and its outward normal.
  vec2 q = abs(c) - halfSize + uRadius;
  vec2 m = max(q, 0.0);
  float len = length(m);
  float d = len + min(max(q.x, q.y), 0.0) - uRadius;
  vec2 n = len > 0.001 ? m / len : (q.x > q.y ? vec2(1.0, 0.0) : vec2(0.0, 1.0));
  n *= vec2(c.x < 0.0 ? -1.0 : 1.0, c.y < 0.0 ? -1.0 : 1.0);

  // Slope of a quarter-circle bevel: 0 on the face, 1 at the rim.
  float e = clamp(1.0 + d / uBevel, 0.0, 1.0);
  float slope = 1.0 - sqrt(max(1.0 - e * e, 0.0));

  vec2 at = p - c * (1.0 - 1.0 / uZoom) - n * slope * uBend;
  vec2 split = n * slope * uDispersion;
  vec4 mid = texture(uBackdrop, at / uSize);
  vec3 col = vec3(
    texture(uBackdrop, (at - split) / uSize).r,
    mid.g,
    texture(uBackdrop, (at + split) / uSize).b
  );

  col = mix(col, uTint.rgb, uTint.a);
  float alpha = mix(mid.a, 1.0, uTint.a);

  // Lit from the top left, with a softer echo on the opposite edge.
  float facing = dot(n, vec2(-0.5547, -0.8321));
  float lit = max(facing, 0.0);
  float echo = max(-facing, 0.0);
  col *= 1.0 - slope * echo * 0.16;
  float rim = smoothstep(-2.4, -0.6, d);
  // Keep the strongest reflections on the curves and the sides nearly clear.
  float reflection = lit * lit * 0.28 + echo * echo * 0.15 + 0.02;
  col += (rim * reflection + slope * lit * 0.07) * uLight;

  // Premultiplied, so a menu that is still fading in does not flash black.
  fragColor = vec4(clamp(col, vec3(0.0), vec3(alpha)), alpha);
}

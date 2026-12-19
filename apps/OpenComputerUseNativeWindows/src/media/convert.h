#pragma once

#include <cstdint>

namespace ocu::media {

struct PixelSize {
    int width = 0;
    int height = 0;
};

// Cost-control option bounds shared with the Go runtime (rtmedia.Config).
inline constexpr int kScalePercentMin = 10;
inline constexpr int kScalePercentMax = 100;
inline constexpr int kScalePercentStep = 5;
inline constexpr int kScalePercentDefault = 100;
inline constexpr int kMaxFpsMin = 1;
inline constexpr int kMaxFpsMax = 30;
inline constexpr int kMaxFpsDefault = 30;

// IsValidScalePercent checks 10..100 on the 5-percent step grid.
bool IsValidScalePercent(int pct);

// IsValidMaxFps checks 1..30.
bool IsValidMaxFps(int fps);

// Applies a linear width/height percentage matching rtmedia.ScaleDimensions:
// 50% of 1920x1200 is 960x600. For pct < 100 each axis is computed as
// max(2, 2 * roundHalfToEven(src * pct / 200)), always even. pct == 100 is an
// identity transform (preserves odd source dimensions).
PixelSize ScaleDimensions(int srcW, int srcH, int scalePercent);

// Computes the final encoder output size: linear scalePercent first, then the
// legacy maxLongEdge cap (FitToMaxLongEdge). Negative/non-positive inputs
// yield {0, 0}.
PixelSize ComputeOutputSize(int srcW, int srcH, int scalePercent, int maxLongEdge);

// Fits (srcW, srcH) into maxLongEdge while preserving aspect ratio.
// Both output dimensions are guaranteed even and >= 2.
PixelSize FitToMaxLongEdge(int srcW, int srcH, int maxLongEdge);

// Converts BGRA8 source pixels (with row pitch in bytes) into NV12 output with
// contiguous Y plane followed by interleaved UV plane. Handles downscaling
// (nearest-neighbor mapping) and even dimensions. Uses BT.709 limited range.
void BgraToNv12(const uint8_t* bgra, int srcStride, int srcW, int srcH,
                uint8_t* nv12, int dstW, int dstH);

}  // namespace ocu::media

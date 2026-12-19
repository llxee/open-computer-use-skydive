#pragma once

#include <cstdint>

namespace ocu::media {

struct PixelSize {
    int width = 0;
    int height = 0;
};

// Fits (srcW, srcH) into maxLongEdge while preserving aspect ratio.
// Both output dimensions are guaranteed even and >= 2.
PixelSize FitToMaxLongEdge(int srcW, int srcH, int maxLongEdge);

// Converts BGRA8 source pixels (with row pitch in bytes) into NV12 output with
// contiguous Y plane followed by interleaved UV plane. Handles downscaling
// (nearest-neighbor mapping) and even dimensions. Uses BT.709 limited range.
void BgraToNv12(const uint8_t* bgra, int srcStride, int srcW, int srcH,
                uint8_t* nv12, int dstW, int dstH);

}  // namespace ocu::media

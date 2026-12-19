#include "media/convert.h"

#include <algorithm>
#include <vector>

namespace ocu::media {

namespace {

inline uint8_t ClampU8(int v) {
    if (v < 0) return 0;
    if (v > 255) return 255;
    return static_cast<uint8_t>(v);
}

// BT.709 limited range coefficients with 8-bit fixed-point rounding.
inline int RgbToY(int r, int g, int b) {
    return ((47 * r + 157 * g + 16 * b + 128) >> 8) + 16;
}
inline int RgbToU(int r, int g, int b) {
    return ((-26 * r - 87 * g + 112 * b + 128) >> 8) + 128;
}
inline int RgbToV(int r, int g, int b) {
    return ((112 * r - 102 * g - 10 * b + 128) >> 8) + 128;
}

}  // namespace

PixelSize FitToMaxLongEdge(int srcW, int srcH, int maxLongEdge) {
    if (srcW <= 0 || srcH <= 0 || maxLongEdge <= 0) return {0, 0};
    const int longEdge = std::max(srcW, srcH);
    double scale = 1.0;
    if (longEdge > maxLongEdge) scale = static_cast<double>(maxLongEdge) / static_cast<double>(longEdge);
    int w = static_cast<int>(static_cast<double>(srcW) * scale + 0.5);
    int h = static_cast<int>(static_cast<double>(srcH) * scale + 0.5);
    w = std::max(2, w & ~1);
    h = std::max(2, h & ~1);
    // Clamp after even rounding so the long edge never exceeds maxLongEdge by 1.
    if (std::max(w, h) > maxLongEdge) {
        if (w >= h) {
            w = maxLongEdge & ~1;
            h = std::max(2, static_cast<int>(static_cast<double>(srcH) * w / srcW + 0.5) & ~1);
        } else {
            h = maxLongEdge & ~1;
            w = std::max(2, static_cast<int>(static_cast<double>(srcW) * h / srcH + 0.5) & ~1);
        }
    }
    return {w, h};
}

void BgraToNv12(const uint8_t* bgra, int srcStride, int srcW, int srcH,
                uint8_t* nv12, int dstW, int dstH) {
    if (bgra == nullptr || nv12 == nullptr || srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0) return;
    if ((dstW & 1) != 0 || (dstH & 1) != 0) return;

    // Precompute horizontal source mapping for nearest-neighbor sampling.
    std::vector<int> xmap(static_cast<size_t>(dstW));
    for (int x = 0; x < dstW; ++x) {
        int sx = static_cast<int>((static_cast<int64_t>(x) * 2 + 1) * srcW / (static_cast<int64_t>(dstW) * 2));
        if (sx < 0) sx = 0;
        if (sx >= srcW) sx = srcW - 1;
        xmap[static_cast<size_t>(x)] = sx;
    }

    uint8_t* yPlane = nv12;
    uint8_t* uvPlane = nv12 + static_cast<size_t>(dstW) * static_cast<size_t>(dstH);

    auto sample = [&](int dstX, int dstY, int& r, int& g, int& b) {
        int sy = static_cast<int>((static_cast<int64_t>(dstY) * 2 + 1) * srcH / (static_cast<int64_t>(dstH) * 2));
        if (sy < 0) sy = 0;
        if (sy >= srcH) sy = srcH - 1;
        const int sx = xmap[static_cast<size_t>(dstX)];
        const uint8_t* p = bgra + static_cast<size_t>(sy) * static_cast<size_t>(srcStride) +
                           static_cast<size_t>(sx) * 4;
        b = p[0];
        g = p[1];
        r = p[2];
    };

    for (int y = 0; y < dstH; y += 2) {
        uint8_t* yRow0 = yPlane + static_cast<size_t>(y) * static_cast<size_t>(dstW);
        uint8_t* yRow1 = yRow0 + dstW;
        uint8_t* uvRow = uvPlane + static_cast<size_t>(y / 2) * static_cast<size_t>(dstW);
        for (int x = 0; x < dstW; x += 2) {
            int r0, g0, b0, r1, g1, b1, r2, g2, b2, r3, g3, b3;
            sample(x, y, r0, g0, b0);
            sample(x + 1, y, r1, g1, b1);
            sample(x, y + 1, r2, g2, b2);
            sample(x + 1, y + 1, r3, g3, b3);
            yRow0[x] = ClampU8(RgbToY(r0, g0, b0));
            yRow0[x + 1] = ClampU8(RgbToY(r1, g1, b1));
            yRow1[x] = ClampU8(RgbToY(r2, g2, b2));
            yRow1[x + 1] = ClampU8(RgbToY(r3, g3, b3));
            const int ar = (r0 + r1 + r2 + r3 + 2) >> 2;
            const int ag = (g0 + g1 + g2 + g3 + 2) >> 2;
            const int ab = (b0 + b1 + b2 + b3 + 2) >> 2;
            uvRow[x] = ClampU8(RgbToU(ar, ag, ab));
            uvRow[x + 1] = ClampU8(RgbToV(ar, ag, ab));
        }
    }
}

}  // namespace ocu::media

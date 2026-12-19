#pragma once

#include <cstdint>
#include <functional>
#include <memory>
#include <string>
#include <vector>

#include "ipc/frame.h"

namespace ocu::media {

// Bounds for the additive capture.start/capture.configure image-tap options.
inline constexpr int kImageTapMinQuality = 1;
inline constexpr int kImageTapMaxQuality = 100;
inline constexpr int kImageTapDefaultQuality = 85;
inline constexpr int kBufferMinFpsMin = 1;
inline constexpr int kBufferMinFpsMax = 30;
inline constexpr int kBufferMinFpsDefault = 5;
inline constexpr size_t kImageTapMinMaxBytes = 16 * 1024;
inline constexpr size_t kImageTapMaxMaxBytes =
    ipc::kMaxImagePayload - ipc::kImageHeaderSize;
inline constexpr size_t kImageTapDefaultMaxBytes = 512 * 1024;

struct ImageTapOptions {
    int sourceWidth = 0;
    int sourceHeight = 0;
    int imageWidth = 0;
    int imageHeight = 0;
    int scalePercent = 100;
    int quality = kImageTapDefaultQuality;
    size_t maxImageBytes = kImageTapDefaultMaxBytes;
    int maxFps = 30;
    int bufferMinFps = kBufferMinFpsDefault;
    uint64_t geometryRevision = 1;
    int32_t monitorLeft = 0;
    int32_t monitorTop = 0;
    int32_t monitorRight = 0;
    int32_t monitorBottom = 0;
    uint32_t dpi = 0;
};

using ImageTapSink = std::function<bool(const ipc::ImageHeader&, const std::vector<uint8_t>&)>;

// ImageTap is a bounded, latest-frame-only background JPEG encoder. The
// capture thread calls Submit() with the current BGRA staging pixels; if a
// frame is due per the strict bufferMinFps/maxFps limiter, Submit copies it
// into a single pending slot and returns immediately. A separate worker thread
// resizes/encodes via built-in Windows Imaging Component (WIC) JPEG and calls
// sink. If the worker is still busy when a newer frame is due, the pending
// frame is overwritten and counted (latest frame wins; no queue growth).
// Nothing is persisted to disk.
class ImageTap {
public:
    ImageTap(ImageTapOptions options, ImageTapSink sink);
    ~ImageTap();
    ImageTap(const ImageTap&) = delete;
    ImageTap& operator=(const ImageTap&) = delete;

    // Starts the worker and waits for its COM/WIC initialization. On failure
    // errReason/errMessage describe why image tap is unavailable.
    bool Start(std::string& errReason, std::string& errMessage);

    // Called from the capture thread with BGRA8 rows. stride is the source row
    // pitch in bytes. ptsUs/capturedAtUs are monotonic since the capture base.
    // Never blocks on encoding and never queues multiple frames.
    void Submit(const uint8_t* bgra, int stride, uint64_t ptsUs, uint64_t capturedAtUs);

    // Updates rate caps live. imageFps is min(bufferMinFps, maxFps); both
    // values are validated/clamped defensively. Does not accumulate credit.
    void SetRate(int maxFps, int bufferMinFps);

    // Stops the worker, discards any pending frame and joins the thread.
    void Stop();

    uint64_t DroppedTotal() const;
    uint64_t EncodedTotal() const;
    uint64_t EncodeFailures() const;
    uint64_t OverwrittenTotal() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace ocu::media

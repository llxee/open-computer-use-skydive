#pragma once

#include <cstdint>
#include <functional>
#include <memory>
#include <string>

#include "media/sample_queue.h"

namespace ocu::media {

struct SessionCallbacks {
    // Sends one encoded sample over the media pipe (called on the writer thread).
    // Returning false means the media pipe failed and the helper must exit.
    std::function<bool(const EncodedSample&)> sendSample;
    std::function<void()> onMediaPipeFailed;
    // Reports an unexpected capture interruption (lock screen, secure desktop,
    // display change, device loss, encode failure). Thread-safe; notification only.
    std::function<void(const std::string& reason, const std::string& message)> onInterrupted;
};

struct StartOptions {
    int fps = 30;
    int bitrateKbps = 5000;
    int maxLongEdge = 1920;
};

struct StartResult {
    std::string encoder;  // "h264_hw" or "h264_sw"
    int width = 0;
    int height = 0;
    int fps = 0;
    int bitrateKbps = 0;
    // Absolute QPC microseconds captured when the helper capture session
    // started. Used only by runtime latency metrics; not part of ocu.control.
    uint64_t baseQpcUs = 0;
};

// Owns the WGC primary-monitor capture -> D3D11 staging -> NV12 conversion ->
// Media Foundation H.264 encode pipeline, the bounded sample queue, the media
// writer thread and the session/lock monitor thread.
class MediaSession {
public:
    explicit MediaSession(SessionCallbacks callbacks);
    ~MediaSession();
    MediaSession(const MediaSession&) = delete;
    MediaSession& operator=(const MediaSession&) = delete;

    // Synchronously initializes WGC/D3D11/MF on the capture thread. On failure
    // errReason is a machine-readable reason (e.g. wgc_unsupported).
    bool Start(const StartOptions& options, StartResult& result, std::string& errReason,
               std::string& errMessage);

    // Stops capture, releases WGC/D3D11/MF resources and joins all threads.
    void Stop();

    bool IsStreaming() const;

    // Applies media.feedback. fps is accepted by the protocol but MVP keeps the
    // negotiated fixed frame rate.
    void Feedback(int targetBitrateKbps, int fps, bool requestKeyframe);

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace ocu::media

#pragma once

#include <cstdint>
#include <functional>
#include <memory>
#include <string>

#include "media/sample_queue.h"
#include "ipc/frame.h"

namespace ocu::media {

struct SessionCallbacks {
    // Sends one encoded sample over the media pipe (called on the writer thread).
    // Returning false means the media pipe failed and the helper must exit.
    std::function<bool(const EncodedSample&)> sendSample;
    // Sends one image-tap JPEG frame over the media pipe (called on the image
    // worker thread). Returning false means the media pipe failed.
    std::function<bool(const ipc::ImageHeader&, const std::vector<uint8_t>&)> sendImage;
    std::function<void()> onMediaPipeFailed;
    // Reports an unexpected capture interruption (lock screen, secure desktop,
    // display change, device loss, encode failure). Thread-safe; notification only.
    std::function<void(const std::string& reason, const std::string& message)> onInterrupted;
};

struct StartOptions {
    int fps = 30;
    int bitrateKbps = 5000;
    int maxLongEdge = 1920;
    // Additive v0.2 cost controls. Defaults preserve legacy behavior.
    int scalePercent = 100;
    int maxFps = 30;
    // Additive image tap (JPEG via WIC) options. Disabled by default so v0.1
    // capture and legacy clients see unchanged media traffic.
    bool imageTap = false;
    int bufferMinFps = 5;
    int imageTapQuality = 85;
    int imageTapMaxBytes = 512 * 1024;
};

struct StartResult {
    std::string encoder;  // "h264_hw" or "h264_sw"
    int width = 0;
    int height = 0;
    int fps = 0;  // actual effective fps cap (min(requested fps, maxFps))
    int bitrateKbps = 0;
    int sourceWidth = 0;
    int sourceHeight = 0;
    int scalePercent = 100;
    int maxFps = 30;
    int requestedFps = 0;
    int requestedMaxFps = 30;
    int requestedScalePercent = 100;
    int requestedBitrateKbps = 0;
    bool imageTap = false;
    int bufferMinFps = 5;
    int imageTapQuality = 85;
    int imageTapMaxBytes = 512 * 1024;
    // Absolute QPC microseconds captured when the helper capture session
    // started. Used only by runtime latency metrics; not part of ocu.control.
    uint64_t baseQpcUs = 0;
};

struct SessionStatus {
    bool streaming = false;
    int width = 0;
    int height = 0;
    int sourceWidth = 0;
    int sourceHeight = 0;
    int scalePercent = 100;
    int maxFps = 30;
    int fps = 0;
    int bitrateKbps = 0;
    int requestedFps = 30;
    int requestedMaxFps = 30;
    int requestedScalePercent = 100;
    int requestedBitrateKbps = 0;
    int measuredFps = 0;
    uint64_t skippedFrames = 0;
    uint64_t droppedFrames = 0;
    bool imageTap = false;
    int bufferMinFps = 5;
    uint64_t imageTapDropped = 0;
    uint64_t imageTapEncoded = 0;
};

struct ConfigureOptions {
    bool hasScalePercent = false;
    int scalePercent = 0;
    bool hasMaxFps = false;
    int maxFps = 0;
    bool hasBitrateKbps = false;
    int bitrateKbps = 0;
    bool requestKeyframe = false;
    bool hasBufferMinFps = false;
    int bufferMinFps = 0;
};

struct ConfigureResult {
    // applied is true only when every requested change is active in the live
    // session. A scalePercent change while streaming reports requiresRestart
    // with applied=false so the caller can stop/restart capture honestly.
    bool applied = false;
    bool requiresRestart = false;
    bool maxFpsApplied = false;
    bool bitrateKbpsApplied = false;
    int pendingScalePercent = 0;
    int pendingMaxFps = 0;
    int pendingBitrateKbps = 0;
    SessionStatus status;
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

    // Applies media.feedback. targetBitrateKbps/requestKeyframe update live
    // encoder/IDR state; a non-zero fps updates the live maxFps cap. Returns
    // the resulting status snapshot.
    SessionStatus Feedback(int targetBitrateKbps, int fps, bool requestKeyframe);

    // Applies capture.configure while streaming. maxFps/bitrate changes apply
    // live; scalePercent changes report requiresRestart (no geometry mutation)
    // so the caller can restart capture with new StartOptions. Never blocks
    // the capture loop or queues frames.
    bool Configure(const ConfigureOptions& options, ConfigureResult& result, std::string& errReason,
                   std::string& errMessage);

    // Thread-safe snapshot of the current session's requested/actual values,
    // measured fps and dropped/skipped frame counters.
    SessionStatus Status() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace ocu::media

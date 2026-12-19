#pragma once

#include <atomic>
#include <cstdint>
#include <memory>
#include <mutex>
#include <string>

#include "ipc/frame.h"
#include "ipc/json.h"
#include "ipc/pipe.h"
#include "media/sample_queue.h"

namespace ocu {

struct ControlServerConfig {
    std::string token;
    uint64_t runtimePid = 0;
    std::string clientVersion;
};

namespace media {
class MediaSession;
struct StartResult;
struct SessionStatus;
}

// Serves the helper side of the control pipe (and writes media samples to the
// media pipe). The main thread runs ReadFrame; media samples are written from
// the MediaSession writer thread.
class ControlServer {
public:
    ControlServer(ipc::PipeChannel& controlPipe, ipc::PipeChannel& mediaPipe,
                  ControlServerConfig config);
    ~ControlServer();
    ControlServer(const ControlServer&) = delete;
    ControlServer& operator=(const ControlServer&) = delete;

    // Returns the helper process exit code (0 on shutdown / clean EOF).
    int Run();

private:
    bool SendControlJson(const json::Value& message);
    bool SendResponse(uint64_t id, const json::Value& result);
    bool SendError(uint64_t id, const std::string& ocuCode, const std::string& message,
                   const json::Value& details);
    bool SendNotification(const std::string& method, const json::Value& params);

    json::Value BuildCapabilities();
    json::Value BuildStartResult(const media::StartResult& start);
    json::Value BuildStatusResult(const media::SessionStatus& status, const char* state);
    bool HandleHello(uint64_t id, const json::Value& params, bool& fatalError);
    void HandleCaptureStart(uint64_t id, const json::Value& params);
    void HandleCaptureStop(uint64_t id, const json::Value& params);
    void HandleCaptureConfigure(uint64_t id, const json::Value& params);
    void HandleMediaFeedback(uint64_t id, const json::Value& params);

    bool SendMediaSample(const media::EncodedSample& sample);
    bool SendImageFrame(const ipc::ImageHeader& header, const std::vector<uint8_t>& jpeg);
    void OnMediaPipeFailed();
    void OnCaptureInterrupted(const std::string& reason, const std::string& message);
    void OnControlPipeFailed();

    ipc::PipeChannel& control_;
    ipc::PipeChannel& media_;
    ControlServerConfig config_;

    std::mutex controlWriteMutex_;
    std::mutex mediaWriteMutex_;
    std::atomic<uint64_t> controlSendSeq_{0};
    std::atomic<uint64_t> mediaSendSeq_{0};
    std::atomic<bool> shutdownRequested_{false};
    std::atomic<bool> shuttingDown_{false};
    std::atomic<bool> mediaFailed_{false};
    std::atomic<bool> helloDone_{false};
    void* controlThreadHandle_ = nullptr;

    std::unique_ptr<media::MediaSession> session_;
    json::Value lastStartResult_;
    bool hasActiveSession_ = false;
};

}  // namespace ocu

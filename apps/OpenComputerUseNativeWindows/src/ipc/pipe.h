#pragma once

#include <atomic>
#include <cstdint>
#include <mutex>
#include <string>
#include <vector>

#include "ipc/frame.h"

namespace ocu::ipc {

enum class ReadStatus { Ok, Eof, Error };

struct FrameReadError {
    std::string ocuCode;
    std::string message;
};

// Client side of a synchronous Windows named pipe (\\.\pipe\...).
class PipeChannel {
public:
    PipeChannel() = default;
    ~PipeChannel();
    PipeChannel(const PipeChannel&) = delete;
    PipeChannel& operator=(const PipeChannel&) = delete;

    // Connects to an existing pipe server. fullPipeName must already include
    // the \\.\pipe\ prefix. Retries while the pipe is busy/not yet created.
    bool Connect(const std::wstring& fullPipeName, uint32_t timeoutMs, std::string& err);

    // Reads and validates one frame. On Error, err contains ocuCode/message.
    ReadStatus ReadFrame(FrameHeader& outHeader, std::vector<uint8_t>& outPayload, FrameReadError& err);

    // Writes a framed payload (thread-safe, serializes writes).
    bool WriteFrame(uint16_t type, uint16_t flags, uint64_t seq,
                    const void* payload, size_t len, std::string& err);

    void Close();
    bool valid() const { return handle_.load() != nullptr; }

private:
    ReadStatus ReadExact(void* buffer, size_t n, size_t& bytesRead, std::string& err);
    bool WriteAllLocked(const void* buffer, size_t n, std::string& err);

    std::atomic<void*> handle_{nullptr};
    std::mutex writeMutex_;
};

// Converts an env pipe name (full "\\\\.\\pipe\\..." or bare pipe name) to a full path.
std::wstring NormalizePipeName(const std::wstring& raw);

}  // namespace ocu::ipc

#include "ipc/pipe.h"

#include <windows.h>

#include <algorithm>
#include <cstring>

namespace ocu::ipc {

namespace {

std::string Win32ErrorText(DWORD code) {
    return "Win32 error " + std::to_string(code);
}

bool IsBrokenPipeError(DWORD e) {
    return e == ERROR_BROKEN_PIPE || e == ERROR_PIPE_NOT_CONNECTED || e == ERROR_NO_DATA ||
           e == ERROR_INVALID_HANDLE || e == ERROR_OPERATION_ABORTED;
}

}  // namespace

PipeChannel::~PipeChannel() { Close(); }

std::wstring NormalizePipeName(const std::wstring& raw) {
    const std::wstring prefix = L"\\\\.\\pipe\\";
    if (raw.size() >= prefix.size() && _wcsnicmp(raw.c_str(), prefix.c_str(), prefix.size()) == 0) {
        return raw;
    }
    // Tolerate a single leading backslash variant.
    if (!raw.empty() && raw[0] == L'\\') {
        return prefix + raw.substr(raw.find_first_not_of(L"\\") == std::wstring::npos
                                       ? raw.size()
                                       : raw.find_first_not_of(L"\\"));
    }
    return prefix + raw;
}

bool PipeChannel::Connect(const std::wstring& fullPipeName, uint32_t timeoutMs, std::string& err) {
    Close();
    const ULONGLONG start = GetTickCount64();
    DWORD lastError = 0;
    for (;;) {
        HANDLE h = CreateFileW(fullPipeName.c_str(), GENERIC_READ | GENERIC_WRITE, 0, nullptr,
                               OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
        if (h != INVALID_HANDLE_VALUE) {
            handle_.store(h);
            return true;
        }
        lastError = GetLastError();
        if (lastError == ERROR_PIPE_BUSY) {
            WaitNamedPipeW(fullPipeName.c_str(), 100);
        } else if (lastError == ERROR_FILE_NOT_FOUND || lastError == ERROR_PATH_NOT_FOUND) {
            Sleep(20);
        } else {
            err = "CreateFileW failed: " + Win32ErrorText(lastError);
            return false;
        }
        if (GetTickCount64() - start >= timeoutMs) {
            err = "timed out connecting to named pipe: " + Win32ErrorText(lastError);
            return false;
        }
    }
}

void PipeChannel::Close() {
    void* p = handle_.exchange(nullptr);
    if (p != nullptr) {
        CloseHandle(static_cast<HANDLE>(p));
    }
}

ReadStatus PipeChannel::ReadExact(void* buffer, size_t n, size_t& bytesRead, std::string& err) {
    bytesRead = 0;
    uint8_t* dst = static_cast<uint8_t*>(buffer);
    HANDLE h = static_cast<HANDLE>(handle_.load());
    while (n > 0) {
        if (h == nullptr) {
            err = "pipe is closed";
            return ReadStatus::Error;
        }
        DWORD got = 0;
        const DWORD want = static_cast<DWORD>(std::min<size_t>(n, 1u << 20));
        if (!ReadFile(h, dst, want, &got, nullptr)) {
            const DWORD e = GetLastError();
            if (IsBrokenPipeError(e)) {
                return bytesRead == 0 ? ReadStatus::Eof : ReadStatus::Eof;
            }
            err = "ReadFile failed: " + Win32ErrorText(e);
            return ReadStatus::Error;
        }
        if (got == 0) {
            return ReadStatus::Eof;
        }
        dst += got;
        n -= got;
        bytesRead += got;
    }
    return ReadStatus::Ok;
}

ReadStatus PipeChannel::ReadFrame(FrameHeader& outHeader, std::vector<uint8_t>& outPayload, FrameReadError& err) {
    uint8_t raw[kFrameHeaderSize];
    size_t got = 0;
    std::string ioErr;
    const ReadStatus hs = ReadExact(raw, kFrameHeaderSize, got, ioErr);
    if (hs != ReadStatus::Ok) {
        if (hs == ReadStatus::Eof && got > 0) {
            err.ocuCode = "helper/protocol_error";
            err.message = "truncated frame header";
            return ReadStatus::Error;
        }
        if (hs == ReadStatus::Error) {
            err.ocuCode = "helper/protocol_error";
            err.message = ioErr.empty() ? "pipe read error" : ioErr;
            return ReadStatus::Error;
        }
        return ReadStatus::Eof;
    }
    if (!DecodeFrameHeader(raw, outHeader, err.ocuCode, err.message)) {
        return ReadStatus::Error;
    }
    outPayload.resize(outHeader.len);
    if (outHeader.len > 0) {
        size_t payloadGot = 0;
        const ReadStatus ps = ReadExact(outPayload.data(), outHeader.len, payloadGot, ioErr);
        if (ps != ReadStatus::Ok) {
            err.ocuCode = "helper/protocol_error";
            err.message = (ps == ReadStatus::Eof) ? "truncated frame payload"
                                                   : (ioErr.empty() ? "pipe read error" : ioErr);
            return ReadStatus::Error;
        }
    }
    return ReadStatus::Ok;
}

bool PipeChannel::WriteAllLocked(const void* buffer, size_t n, std::string& err) {
    HANDLE h = static_cast<HANDLE>(handle_.load());
    if (h == nullptr) {
        err = "pipe is closed";
        return false;
    }
    const uint8_t* src = static_cast<const uint8_t*>(buffer);
    while (n > 0) {
        DWORD written = 0;
        const DWORD chunk = static_cast<DWORD>(std::min<size_t>(n, 1u << 20));
        if (!WriteFile(h, src, chunk, &written, nullptr)) {
            const DWORD e = GetLastError();
            err = "WriteFile failed: " + Win32ErrorText(e);
            return false;
        }
        if (written == 0) {
            err = "WriteFile wrote zero bytes";
            return false;
        }
        src += written;
        n -= written;
    }
    return true;
}

bool PipeChannel::WriteFrame(uint16_t type, uint16_t flags, uint64_t seq,
                             const void* payload, size_t len, std::string& err) {
    if (len > 0xFFFFFFFFu) {
        err = "payload too large";
        return false;
    }
    uint8_t header[kFrameHeaderSize];
    header[0] = 'O';
    header[1] = 'C';
    header[2] = 'U';
    header[3] = 'H';
    WriteU16LE(header + 4, kFrameVersion);
    WriteU16LE(header + 6, type);
    WriteU16LE(header + 8, flags);
    WriteU64LE(header + 10, seq);
    WriteU32LE(header + 18, static_cast<uint32_t>(len));
    std::lock_guard<std::mutex> lock(writeMutex_);
    if (!WriteAllLocked(header, sizeof(header), err)) return false;
    if (len > 0 && !WriteAllLocked(payload, len, err)) return false;
    return true;
}

}  // namespace ocu::ipc

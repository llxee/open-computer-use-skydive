#include <windows.h>

#include <winrt/Windows.Foundation.h>

#include <cstdio>
#include <cstdlib>
#include <cwchar>
#include <string>

#include "ipc/control_server.h"
#include "ipc/pipe.h"
#include "version.h"
#include "win/win_util.h"

namespace {

std::wstring ReadEnv(const wchar_t* name) {
    const DWORD needed = GetEnvironmentVariableW(name, nullptr, 0);
    if (needed == 0) return {};
    std::wstring value(needed, L'\0');
    const DWORD written = GetEnvironmentVariableW(name, value.data(), needed);
    if (written == 0) return {};
    value.resize(written);
    return value;
}

uint64_t ParsePidEnv(const std::wstring& raw) {
    if (raw.empty()) return 0;
    wchar_t* end = nullptr;
    const unsigned long long value = wcstoull(raw.c_str(), &end, 10);
    if (end == raw.c_str() || (end != nullptr && *end != L'\0')) return 0;
    return static_cast<uint64_t>(value);
}

}  // namespace

int main(int argc, char** argv) {
    if (argc == 2) {
        if (std::string(argv[1]) == "--version") {
            std::printf("ocu-native-helper %s\n", ocu::kHelperVersion);
            return 0;
        }
        std::fprintf(stderr, "usage: ocu-native-helper [--version]\n");
        return 2;
    }
    if (argc > 2) {
        std::fprintf(stderr, "usage: ocu-native-helper [--version]\n");
        return 2;
    }

    // Per-monitor v2 DPI awareness so monitor rectangles are physical pixels.
    SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);

    const std::wstring controlPipeRaw = ReadEnv(L"OCU_HELPER_CONTROL_PIPE");
    const std::wstring mediaPipeRaw = ReadEnv(L"OCU_HELPER_MEDIA_PIPE");
    const std::wstring tokenWide = ReadEnv(L"OCU_HELPER_TOKEN");
    const std::wstring runtimePidRaw = ReadEnv(L"OCU_HELPER_RUNTIME_PID");
    const std::wstring clientVersionWide = ReadEnv(L"OCU_HELPER_CLIENT_VERSION");

    if (controlPipeRaw.empty() || mediaPipeRaw.empty() || tokenWide.empty()) {
        std::fprintf(stderr,
                     "ocu-native-helper: missing OCU_HELPER_CONTROL_PIPE, OCU_HELPER_MEDIA_PIPE "
                     "or OCU_HELPER_TOKEN environment variable\n");
        return 2;
    }

    // WinRT apartment for WGC capability probing on the control thread. The
    // capture thread initializes its own MTA; no capture/WGC objects are created here.
    try {
        winrt::init_apartment(winrt::apartment_type::multi_threaded);
    } catch (...) {
        // Capability probes will report WGC unavailable if WinRT cannot initialize.
    }

    ocu::ipc::PipeChannel controlPipe;
    std::string connectErr;
    const std::wstring controlPipeName = ocu::ipc::NormalizePipeName(controlPipeRaw);
    if (!controlPipe.Connect(controlPipeName, 10000, connectErr)) {
        std::fprintf(stderr, "ocu-native-helper: failed to connect control pipe: %s\n",
                     connectErr.c_str());
        return 1;
    }

    ocu::ipc::PipeChannel mediaPipe;
    const std::wstring mediaPipeName = ocu::ipc::NormalizePipeName(mediaPipeRaw);
    if (!mediaPipe.Connect(mediaPipeName, 10000, connectErr)) {
        std::fprintf(stderr, "ocu-native-helper: failed to connect media pipe: %s\n",
                     connectErr.c_str());
        return 1;
    }

    ocu::ControlServerConfig config;
    config.token = ocu::win::WideToUtf8(tokenWide);
    config.runtimePid = ParsePidEnv(runtimePidRaw);
    config.clientVersion = ocu::win::WideToUtf8(clientVersionWide);

    ocu::ControlServer server(controlPipe, mediaPipe, std::move(config));
    return server.Run();
}

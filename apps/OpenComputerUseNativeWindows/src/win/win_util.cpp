#include "win/win_util.h"

#include <algorithm>
#include <cstdio>
#include <vector>

namespace ocu::win {

uint64_t QpcNowUs() {
    static const uint64_t freq = []() {
        LARGE_INTEGER f{};
        QueryPerformanceFrequency(&f);
        return static_cast<uint64_t>(f.QuadPart > 0 ? f.QuadPart : 1);
    }();
    LARGE_INTEGER now{};
    QueryPerformanceCounter(&now);
    const uint64_t ticks = static_cast<uint64_t>(now.QuadPart);
    // Split to avoid overflowing ticks * 1e6 for long uptimes.
    return (ticks / freq) * 1000000ULL + ((ticks % freq) * 1000000ULL) / freq;
}

std::wstring Utf8ToWide(const std::string& utf8) {
    if (utf8.empty()) return {};
    const int needed = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, utf8.data(),
                                           static_cast<int>(utf8.size()), nullptr, 0);
    if (needed <= 0) return {};
    std::wstring out(static_cast<size_t>(needed), L'\0');
    MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, utf8.data(), static_cast<int>(utf8.size()),
                        out.data(), needed);
    return out;
}

std::string WideToUtf8(const std::wstring& wide) {
    if (wide.empty()) return {};
    const int needed = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, wide.data(),
                                           static_cast<int>(wide.size()), nullptr, 0, nullptr, nullptr);
    if (needed <= 0) return {};
    std::string out(static_cast<size_t>(needed), '\0');
    WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, wide.data(), static_cast<int>(wide.size()),
                        out.data(), needed, nullptr, nullptr);
    return out;
}

std::string FormatWinError(HRESULT hr, const char* context) {
    std::string out;
    if (context != nullptr && context[0] != '\0') {
        out += context;
        out += ": ";
    }
    char buf[32];
    snprintf(buf, sizeof(buf), "0x%08lX", static_cast<unsigned long>(hr));
    out += buf;
    if (HRESULT_FACILITY(hr) == FACILITY_WIN32) {
        const DWORD code = HRESULT_CODE(hr);
        wchar_t* msg = nullptr;
        const DWORD n = FormatMessageW(FORMAT_MESSAGE_ALLOCATE_BUFFER | FORMAT_MESSAGE_FROM_SYSTEM |
                                           FORMAT_MESSAGE_IGNORE_INSERTS,
                                       nullptr, code, 0, reinterpret_cast<LPWSTR>(&msg), 0, nullptr);
        if (n > 0 && msg != nullptr) {
            std::wstring w(msg, n);
            while (!w.empty() && (w.back() == L'\r' || w.back() == L'\n' || w.back() == L' ')) w.pop_back();
            out += " (";
            out += WideToUtf8(w);
            out += ")";
        }
        if (msg != nullptr) LocalFree(msg);
    }
    return out;
}

bool ConstantTimeEquals(const std::string& a, const std::string& b) {
    const size_t maxLen = std::max(a.size(), b.size());
    unsigned int diff = static_cast<unsigned int>(a.size() ^ b.size());
    for (size_t i = 0; i < maxLen; ++i) {
        const unsigned char ca = i < a.size() ? static_cast<unsigned char>(a[i]) : 0;
        const unsigned char cb = i < b.size() ? static_cast<unsigned char>(b[i]) : 0;
        diff |= static_cast<unsigned int>(ca ^ cb);
    }
    return diff == 0;
}

namespace {

BOOL CALLBACK EnumMonitorProc(HMONITOR monitor, HDC, LPRECT, LPARAM lparam) {
    auto* state = reinterpret_cast<std::pair<HMONITOR, RECT*>*>(lparam);
    MONITORINFO mi{};
    mi.cbSize = sizeof(mi);
    if (GetMonitorInfoW(monitor, &mi)) {
        if ((mi.dwFlags & MONITORINFOF_PRIMARY) != 0) {
            state->first = monitor;
            if (state->second != nullptr) *state->second = mi.rcMonitor;
            return FALSE;  // stop enumeration
        }
    }
    return TRUE;
}

}  // namespace

HMONITOR PrimaryMonitor(RECT* rectOut) {
    std::pair<HMONITOR, RECT*> state{nullptr, rectOut};
    // The callback returns FALSE to stop enumeration once the primary monitor is
    // found; EnumDisplayMonitors then also returns FALSE. That is expected, so
    // rely on the captured state rather than the EnumDisplayMonitors result.
    EnumDisplayMonitors(nullptr, nullptr, EnumMonitorProc, reinterpret_cast<LPARAM>(&state));
    return state.first;
}

bool IsInteractiveDesktop(std::string* desktopNameOut) {
    HDESK desktop = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS | DESKTOP_SWITCHDESKTOP);
    if (desktop == nullptr) {
        if (desktopNameOut != nullptr) desktopNameOut->clear();
        return false;
    }
    wchar_t name[256] = {};
    DWORD needed = 0;
    const BOOL ok = GetUserObjectInformationW(desktop, UOI_NAME, name,
                                              static_cast<DWORD>(sizeof(name) - sizeof(wchar_t)), &needed);
    CloseDesktop(desktop);
    if (!ok) {
        if (desktopNameOut != nullptr) desktopNameOut->clear();
        return false;
    }
    std::wstring wname(name);
    if (desktopNameOut != nullptr) *desktopNameOut = WideToUtf8(wname);
    return _wcsicmp(wname.c_str(), L"Default") == 0;
}

}  // namespace ocu::win

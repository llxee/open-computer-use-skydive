#pragma once

#include <windows.h>

#include <cstdint>
#include <string>

namespace ocu::win {

uint64_t QpcNowUs();

std::wstring Utf8ToWide(const std::string& utf8);
std::string WideToUtf8(const std::wstring& wide);
std::string FormatWinError(HRESULT hr, const char* context = nullptr);

// Constant-time comparison for the helper IPC token.
bool ConstantTimeEquals(const std::string& a, const std::string& b);

// Finds the primary monitor via EnumDisplayMonitors + MONITORINFOF_PRIMARY.
// Returns nullptr if enumeration fails or no primary monitor is present.
HMONITOR PrimaryMonitor(RECT* rectOut);

// Returns true when the current input desktop is the interactive "Default"
// desktop (i.e. not locked, not a secure desktop, and in an interactive session).
bool IsInteractiveDesktop(std::string* desktopNameOut = nullptr);

}  // namespace ocu::win

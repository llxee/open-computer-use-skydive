param(
    [string]$OperationPath,
    # Keep running and answer one JSON operation per stdin line, so each call skips PowerShell startup and type
    # compilation. Responses are single lines prefixed with the record separator character and "OCU ".
    [switch]$Serve
)
if (-not $Serve -and [string]::IsNullOrWhiteSpace($OperationPath)) { throw "OperationPath is required unless -Serve is set" }

$ErrorActionPreference = "Stop"
$DefaultTextLimit = 500
$AccessibilityTreeMaxNodeCount = 1200
$AccessibilityTreeMaxDepth = 64
$MinimumScreenshotDimension = 24
$MinimumScreenshotArea = 20000
$HangProbeTimeoutMs = 1000

# Set output encoding to UTF-8 to properly handle non-ASCII characters
$OutputEncoding = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Drawing

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
using System.Text;

public static class OCUWin32 {
    [StructLayout(LayoutKind.Sequential)]
    public struct RECT {
        public int Left;
        public int Top;
        public int Right;
        public int Bottom;
    }

    [StructLayout(LayoutKind.Sequential)]
    public struct POINT {
        public int X;
        public int Y;
    }

    [DllImport("user32.dll")]
    public static extern bool GetWindowRect(IntPtr hWnd, out RECT rect);

    [DllImport("user32.dll")]
    public static extern bool IsWindowVisible(IntPtr hWnd);

    [DllImport("user32.dll")]
    public static extern bool IsIconic(IntPtr hWnd);

    [DllImport("user32.dll")]
    public static extern int GetSystemMetrics(int index);

    [DllImport("dwmapi.dll")]
    public static extern int DwmGetWindowAttribute(IntPtr hWnd, int attribute, out int value, int valueSize);

    public class TopWindow {
        public IntPtr Handle, Owner, ContentHandle;
        public uint ProcessId, HostProcessId;
        public bool Enabled, Hosted;
        public string Title, ClassName;
        public uint Style, ExStyle;
    }

    private delegate bool EnumWindowsProc(IntPtr hwnd, IntPtr parameter);
    [DllImport("user32.dll")]
    private static extern bool EnumWindows(EnumWindowsProc callback, IntPtr parameter);
    [DllImport("user32.dll")]
    private static extern IntPtr GetWindow(IntPtr hwnd, uint command);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string className, string title);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int GetWindowText(IntPtr hwnd, System.Text.StringBuilder text, int size);

    public static IntPtr FindDescendantByClass(IntPtr root, string className, int maxDepth) {
        if (root == IntPtr.Zero || maxDepth < 0) return IntPtr.Zero;
        IntPtr child = FindWindowEx(root, IntPtr.Zero, className, null);
        if (child != IntPtr.Zero) return child;
        for (IntPtr current = FindWindowEx(root, IntPtr.Zero, null, null); current != IntPtr.Zero;
             current = FindWindowEx(root, current, null, null)) {
            IntPtr found = FindDescendantByClass(current, className, maxDepth - 1);
            if (found != IntPtr.Zero) return found;
        }
        return IntPtr.Zero;
    }

    [DllImport("user32.dll", SetLastError = true)]
    private static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool CloseDesktop(IntPtr desktop);
    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool GetUserObjectInformation(IntPtr hObj, int nIndex, System.Text.StringBuilder pvInfo, int nLength, out int lpnLengthNeeded);

    // True only while the active input desktop is the normal interactive
    // "Default" desktop. UAC/lock/Winlogon secure desktops return false.
    public static bool IsDefaultInputDesktop() {
        IntPtr desktop = OpenInputDesktop(0, false, 0x0001 /* DESKTOP_READOBJECTS */);
        if (desktop == IntPtr.Zero) return false;
        try {
            System.Text.StringBuilder name = new System.Text.StringBuilder(256);
            int needed;
            if (!GetUserObjectInformation(desktop, 2 /* UOI_NAME */, name, 256, out needed)) return false;
            return string.Equals(name.ToString(), "Default", StringComparison.OrdinalIgnoreCase);
        } finally {
            CloseDesktop(desktop);
        }
    }

    // Visible top-level windows in z-order, topmost first. A UWP app's window is an ApplicationFrameWindow that
    // belongs to ApplicationFrameHost.exe; it is reported under the pid of the app whose CoreWindow it hosts.
    public static System.Collections.Generic.List<TopWindow> TopLevelWindows() {
        System.Collections.Generic.List<TopWindow> windows = new System.Collections.Generic.List<TopWindow>();
        EnumWindows(delegate(IntPtr hwnd, IntPtr parameter) {
            if (!IsWindowVisible(hwnd)) return true;
            TopWindow window = new TopWindow();
            window.Handle = hwnd;
            window.Owner = GetWindow(hwnd, 4 /* GW_OWNER */);
            window.Enabled = IsWindowEnabled(hwnd);
            GetWindowThreadProcessId(hwnd, out window.ProcessId);
            window.HostProcessId = window.ProcessId;
            // Do not reinterpret an ordinary window just because it has a child with this class name.
            if (ClassName(hwnd) == "ApplicationFrameWindow") {
                IntPtr core = FindWindowEx(hwnd, IntPtr.Zero, "Windows.UI.Core.CoreWindow", null);
                uint corePid;
                if (core != IntPtr.Zero && GetWindowThreadProcessId(core, out corePid) != 0 && corePid != 0) {
                    window.Hosted = corePid != window.ProcessId;
                    window.ContentHandle = core;
                    window.ProcessId = corePid;
                }
            }
            window.ClassName = ClassName(hwnd);
            window.Style = (uint)GetWindowLong(hwnd, -16);
            window.ExStyle = (uint)GetWindowLong(hwnd, -20);
            System.Text.StringBuilder title = new System.Text.StringBuilder(512);
            GetWindowText(hwnd, title, title.Capacity);
            window.Title = title.ToString();
            windows.Add(window);
            return true;
        }, IntPtr.Zero);
        return windows;
    }

    [DllImport("user32.dll", SetLastError = true)]
    public static extern bool PrintWindow(IntPtr hwnd, IntPtr hdc, uint flags);

    [DllImport("user32.dll")]
    public static extern bool GetClientRect(IntPtr hwnd, out RECT rect);

    [DllImport("user32.dll")]
    public static extern IntPtr ChildWindowFromPointEx(IntPtr hwnd, POINT point, uint flags);

    [DllImport("user32.dll")]
    public static extern bool IsWindowEnabled(IntPtr hwnd);

    [DllImport("user32.dll")]
    public static extern bool IsChild(IntPtr parent, IntPtr child);

    [DllImport("user32.dll")]
    public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint processId);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int GetClassName(IntPtr hwnd, System.Text.StringBuilder name, int count);

    public static string WindowClass(IntPtr hwnd, uint expectedProcessId) {
        uint pid;
        if (hwnd == IntPtr.Zero || GetWindowThreadProcessId(hwnd, out pid) == 0 || pid != expectedProcessId)
            return null;
        var name = new System.Text.StringBuilder(256);
        return GetClassName(hwnd, name, name.Capacity) > 0 ? name.ToString() : null;
    }

    // Hit-test inside the requested window, never against the desktop occluder.
    public static IntPtr ClickTarget(IntPtr root, int x, int y) {
        uint rootPid; GetWindowThreadProcessId(root, out rootPid);
        IntPtr current = root;
        for (int depth = 0; depth < 64; depth++) {
            uint pid; GetWindowThreadProcessId(current, out pid);
            if (rootPid == 0 || pid != rootPid || (current != root && !IsChild(root, current)))
                throw new InvalidOperationException("Click target process/window changed; observe again.");
            if (!IsWindowEnabled(current))
                throw new InvalidOperationException("Click target is disabled.");
            POINT point = new POINT { X = x, Y = y }; RECT client;
            if (!ScreenToClient(current, ref point) || !GetClientRect(current, out client) ||
                point.X < client.Left || point.Y < client.Top || point.X >= client.Right || point.Y >= client.Bottom)
                throw new InvalidOperationException("Posted click is outside the target client area; use accessibility for window chrome.");
            // Skip hidden children, but keep disabled controls so they are refused,
            // rather than delivering their click to the parent underneath them.
            IntPtr child = ChildWindowFromPointEx(current, point, 1);
            if (child == IntPtr.Zero || child == current) return current;
            current = child;
        }
        throw new InvalidOperationException("Click target hierarchy is too deep.");
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct GUITHREADINFO {
        public int cbSize, flags;
        public IntPtr hwndActive, hwndFocus, hwndCapture, hwndMenuOwner, hwndMoveSize, hwndCaret;
        public RECT rcCaret;
    }

    [DllImport("user32.dll")]
    private static extern bool GetGUIThreadInfo(uint threadId, ref GUITHREADINFO info);

    // The window with keyboard focus on the target window's own GUI thread, or zero when that thread has none.
    public static IntPtr FocusedWindow(IntPtr window) {
        uint pid;
        uint thread = GetWindowThreadProcessId(window, out pid);
        GUITHREADINFO info = new GUITHREADINFO();
        info.cbSize = Marshal.SizeOf(typeof(GUITHREADINFO));
        if (thread == 0 || !GetGUIThreadInfo(thread, ref info)) return IntPtr.Zero;
        uint focusPid;
        if (info.hwndFocus == IntPtr.Zero || GetWindowThreadProcessId(info.hwndFocus, out focusPid) == 0 || focusPid != pid)
            return IntPtr.Zero;
        return info.hwndFocus;
    }

    public static string ClassName(IntPtr hwnd) {
        StringBuilder name = new StringBuilder(256);
        return GetClassName(hwnd, name, name.Capacity) > 0 ? name.ToString() : "";
    }

    [DllImport("user32.dll", EntryPoint = "GetWindowLongW")]
    public static extern int GetWindowLong(IntPtr hwnd, int index);

    [DllImport("user32.dll")]
    public static extern bool ScreenToClient(IntPtr hWnd, ref POINT point);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern bool PostMessage(IntPtr hWnd, UInt32 msg, IntPtr wParam, IntPtr lParam);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern IntPtr SendMessage(IntPtr hWnd, UInt32 msg, IntPtr wParam, IntPtr lParam);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern IntPtr SendMessage(IntPtr hWnd, UInt32 msg, IntPtr wParam, string lParam);

    [DllImport("user32.dll")]
    private static extern bool IsWindow(IntPtr hWnd);
    [DllImport("user32.dll")]
    private static extern bool IsHungAppWindow(IntPtr hWnd);
    [DllImport("kernel32.dll", EntryPoint = "SetLastError")]
    private static extern void ClearLastError(uint error);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern IntPtr SendMessageTimeout(IntPtr hWnd, UInt32 msg, IntPtr wParam, IntPtr lParam, uint flags, uint timeout, out IntPtr result);

    // A window whose thread has stopped pumping messages: Windows already flags it hung, or it does not answer
    // WM_NULL within timeoutMs. A handle that is no longer a window is not called hung.
    public static bool IsHung(IntPtr hWnd, uint timeoutMs) {
        IntPtr result;
        if (!IsWindow(hWnd)) return false;
        if (IsHungAppWindow(hWnd)) return true;
        ClearLastError(0);
        if (SendMessageTimeout(hWnd, 0 /* WM_NULL */, IntPtr.Zero, IntPtr.Zero,
            0x0022 /* SMTO_ABORTIFHUNG | SMTO_ERRORONEXIT */, timeoutMs, out result) != IntPtr.Zero) return false;
        int error = Marshal.GetLastWin32Error();
        if (error == 0 || error == 1460 /* ERROR_TIMEOUT */) return true;
        // A rejected probe (e.g. UIPI) is not evidence that the app hung.
        throw new System.ComponentModel.Win32Exception(error, "Window response probe failed");
    }

    [DllImport("user32.dll")]
    public static extern bool SetProcessDpiAwarenessContext(IntPtr value);

    [DllImport("user32.dll")]
    public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr value);

    [DllImport("user32.dll")]
    public static extern bool SetCursorPos(int x, int y);

    [DllImport("user32.dll")]
    public static extern bool GetCursorPos(out POINT point);

    [DllImport("user32.dll")]
    public static extern IntPtr WindowFromPoint(POINT point);
    [DllImport("user32.dll")]
    public static extern IntPtr MonitorFromPoint(POINT point, uint flags);
    [DllImport("user32.dll")]
    public static extern IntPtr GetAncestor(IntPtr hwnd, uint flags);
    [DllImport("user32.dll")]
    public static extern short GetAsyncKeyState(int key);
    [DllImport("user32.dll")]
    private static extern uint MapVirtualKey(uint uCode, uint uMapType);
    [DllImport("user32.dll")]
    public static extern IntPtr GetThreadDpiAwarenessContext();
    [DllImport("user32.dll")]
    public static extern int GetAwarenessFromDpiAwarenessContext(IntPtr context);

    [StructLayout(LayoutKind.Sequential)]
    public struct MOUSEINPUT {
        public int dx, dy;
        public uint mouseData, flags, time;
        public UIntPtr extra;
    }
    [StructLayout(LayoutKind.Sequential)]
    public struct KEYBDINPUT {
        public ushort key, scan;
        public uint flags, time;
        public UIntPtr extra;
    }
    [StructLayout(LayoutKind.Explicit)]
    public struct INPUTUNION {
        [FieldOffset(0)] public MOUSEINPUT mouse;
        [FieldOffset(0)] public KEYBDINPUT keyboard;
    }
    [StructLayout(LayoutKind.Sequential)]
    public struct INPUT { public uint type; public INPUTUNION data; }
    [DllImport("user32.dll", SetLastError = true)]
    private static extern uint SendInput(uint count, INPUT[] inputs, int size);
    private static void Send(INPUT input) {
        if (SendInput(1, new[] { input }, Marshal.SizeOf(typeof(INPUT))) != 1)
            throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "SendInput failed (possibly blocked by desktop/integrity restrictions)");
    }
    public static void MouseInput(uint flags, int data) {
        INPUT input = new INPUT();
        input.data.mouse.flags = flags;
        input.data.mouse.mouseData = unchecked((uint)data);
        Send(input);
    }
    // Absolute virtual-desktop pointer move via SendInput (never a posted
    // window message). Coordinates map physical pixels to the 0..65535 space.
    public static void MouseMoveAbsolute(int x, int y) {
        int vx = GetSystemMetrics(76), vy = GetSystemMetrics(77);
        int vw = GetSystemMetrics(78), vh = GetSystemMetrics(79);
        if (vw <= 1 || vh <= 1) throw new InvalidOperationException("Virtual screen bounds are unavailable.");
        int nx = (int)Math.Round(((double)(x - vx) * 65535.0) / (double)(vw - 1));
        int ny = (int)Math.Round(((double)(y - vy) * 65535.0) / (double)(vh - 1));
        if (nx < 0) nx = 0;
        if (nx > 65535) nx = 65535;
        if (ny < 0) ny = 0;
        if (ny > 65535) ny = 65535;
        INPUT input = new INPUT();
        input.type = 0;
        input.data.mouse.dx = nx;
        input.data.mouse.dy = ny;
        input.data.mouse.flags = 0x0001u | 0x8000u | 0x4000u; // MOVE | ABSOLUTE | VIRTUALDESK
        Send(input);
    }
    public static void KeyInput(int key, bool up) {
        INPUT input = new INPUT(); input.type = 1;
        input.data.keyboard.key = (ushort)key;
        input.data.keyboard.scan = (ushort)MapVirtualKey((uint)key, 0);
        bool extended = (key >= 0x21 && key <= 0x2e) || key == 0x5b || key == 0x5c || key == 0x5d;
        input.data.keyboard.flags = (up ? 2u : 0u) | (extended ? 1u : 0u);
        Send(input);
    }
    public static void UnicodeInput(int ch, bool up) {
        INPUT input = new INPUT(); input.type = 1;
        input.data.keyboard.key = 0;
        input.data.keyboard.scan = (ushort)ch;
        input.data.keyboard.flags = 0x0004u | (up ? 2u : 0u);
        Send(input);
    }

    [DllImport("user32.dll")]
    public static extern IntPtr GetForegroundWindow();

    [DllImport("user32.dll")]
    public static extern bool SetForegroundWindow(IntPtr hWnd);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint access, bool inherit, uint processId);
    [DllImport("kernel32.dll")]
    private static extern bool CloseHandle(IntPtr handle);
    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool GetTokenInformation(IntPtr token, int infoClass, IntPtr info, int length, out int returned);
    [DllImport("advapi32.dll")]
    private static extern IntPtr GetSidSubAuthorityCount(IntPtr sid);
    [DllImport("advapi32.dll")]
    private static extern IntPtr GetSidSubAuthority(IntPtr sid, uint index);

    // The process's mandatory integrity level (0x2000 medium, 0x3000 high, 0x4000 system), or -1 if unreadable.
    public static int IntegrityLevel(uint processId) {
        IntPtr process = OpenProcess(0x1000 /* PROCESS_QUERY_LIMITED_INFORMATION */, false, processId);
        if (process == IntPtr.Zero) return -1;
        IntPtr token = IntPtr.Zero, buffer = IntPtr.Zero;
        try {
            if (!OpenProcessToken(process, 0x0008 /* TOKEN_QUERY */, out token)) return -1;
            int length;
            GetTokenInformation(token, 25 /* TokenIntegrityLevel */, IntPtr.Zero, 0, out length);
            if (length <= 0) return -1;
            buffer = Marshal.AllocHGlobal(length);
            if (!GetTokenInformation(token, 25, buffer, length, out length)) return -1;
            IntPtr sid = Marshal.ReadIntPtr(buffer); // TOKEN_MANDATORY_LABEL.Label.Sid
            int count = Marshal.ReadByte(GetSidSubAuthorityCount(sid));
            return count == 0 ? -1 : Marshal.ReadInt32(GetSidSubAuthority(sid, (uint)(count - 1)));
        } finally {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
            if (token != IntPtr.Zero) CloseHandle(token);
            CloseHandle(process);
        }
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct LVITEMW {
        public uint mask;
        public int iItem;
        public int iSubItem;
        public uint state;
        public uint stateMask;
        public IntPtr pszText;
        public int cchTextMax;
        public int iImage;
        public IntPtr lParam;
        public int iIndent;
        public int iGroupId;
        public uint cColumns;
        public IntPtr puColumns;
        public IntPtr piColFmt;
        public int iGroup;
    }

    public class DesktopIcon {
        public string Label;
        public int X, Y, Width, Height;
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr VirtualAllocEx(IntPtr process, IntPtr address, UIntPtr size, uint allocationType, uint protect);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool VirtualFreeEx(IntPtr process, IntPtr address, UIntPtr size, uint freeType);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool WriteProcessMemory(IntPtr process, IntPtr address, IntPtr buffer, UIntPtr size, out UIntPtr written);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool ReadProcessMemory(IntPtr process, IntPtr address, IntPtr buffer, UIntPtr size, out UIntPtr read);
    [DllImport("user32.dll")]
    private static extern bool ClientToScreen(IntPtr hWnd, ref POINT point);

    private static IntPtr DesktopListViewMessage(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam) {
        IntPtr result;
        if (SendMessageTimeout(hWnd, msg, wParam, lParam, 0x0002 /* SMTO_ABORTIFHUNG */, 800, out result) == IntPtr.Zero) return IntPtr.Zero;
        return result;
    }

    // Enumerate desktop shell icon labels and bounds from the explorer
    // SysListView32, which UIA often does not expose as children. Read-only
    // cross-process LVITEM text; returns an empty list on any failure.
    public static System.Collections.Generic.List<DesktopIcon> DesktopIcons(IntPtr listView) {
        System.Collections.Generic.List<DesktopIcon> icons = new System.Collections.Generic.List<DesktopIcon>();
        if (listView == IntPtr.Zero) return icons;
        uint pid;
        if (GetWindowThreadProcessId(listView, out pid) == 0 || pid == 0) return icons;
        IntPtr process = OpenProcess(0x0008u | 0x0010u | 0x0020u | 0x0400u, false, pid);
        if (process == IntPtr.Zero) return icons;
        IntPtr remote = IntPtr.Zero;
        IntPtr local = IntPtr.Zero;
        try {
            remote = VirtualAllocEx(process, IntPtr.Zero, (UIntPtr)4096, 0x3000u, 0x04u);
            if (remote == IntPtr.Zero) return icons;
            local = Marshal.AllocHGlobal(4096);
            IntPtr countResult = DesktopListViewMessage(listView, 0x1004u /* LVM_GETITEMCOUNT */, IntPtr.Zero, IntPtr.Zero);
            int count = countResult.ToInt32();
            if (count <= 0) return icons;
            if (count > 200) count = 200;
            int itemSize = Marshal.SizeOf(typeof(LVITEMW));
            if (itemSize > 240 || itemSize < 64) return icons;
            IntPtr remoteItem = remote;
            IntPtr remoteRect = IntPtr.Add(remote, 256);
            IntPtr remoteText = IntPtr.Add(remote, 512);
            UIntPtr transferred;
            for (int i = 0; i < count; i++) {
                LVITEMW item = new LVITEMW();
                item.mask = 0x0001u /* LVIF_TEXT */;
                item.iItem = i;
                item.iSubItem = 0;
                item.pszText = remoteText;
                item.cchTextMax = 260;
                Marshal.StructureToPtr(item, local, false);
                if (!WriteProcessMemory(process, remoteItem, local, (UIntPtr)itemSize, out transferred)) continue;
                DesktopListViewMessage(listView, 0x1073u /* LVM_GETITEMTEXTW */, (IntPtr)i, remoteItem);
                if (!ReadProcessMemory(process, remoteText, IntPtr.Add(local, 512), (UIntPtr)520, out transferred)) continue;
                string label = Marshal.PtrToStringUni(IntPtr.Add(local, 512), 260);
                if (label == null) label = "";
                int nul = label.IndexOf('\0');
                if (nul >= 0) label = label.Substring(0, nul);
                Marshal.WriteInt32(local, 256, 0);
                Marshal.WriteInt32(local, 260, 0);
                Marshal.WriteInt32(local, 264, 0);
                Marshal.WriteInt32(local, 268, 0);
                if (!WriteProcessMemory(process, remoteRect, IntPtr.Add(local, 256), (UIntPtr)16, out transferred)) continue;
                if (DesktopListViewMessage(listView, 0x100Eu /* LVM_GETITEMRECT */, (IntPtr)i, remoteRect) == IntPtr.Zero) continue;
                if (!ReadProcessMemory(process, remoteRect, IntPtr.Add(local, 256), (UIntPtr)16, out transferred)) continue;
                int left = Marshal.ReadInt32(local, 256), top = Marshal.ReadInt32(local, 260);
                int right = Marshal.ReadInt32(local, 264), bottom = Marshal.ReadInt32(local, 268);
                POINT tl = new POINT(); tl.X = left; tl.Y = top;
                POINT br = new POINT(); br.X = right; br.Y = bottom;
                if (!ClientToScreen(listView, ref tl) || !ClientToScreen(listView, ref br)) continue;
                int width = br.X - tl.X, height = br.Y - tl.Y;
                if (width <= 0 || height <= 0) continue;
                DesktopIcon icon = new DesktopIcon();
                icon.Label = label;
                icon.X = tl.X; icon.Y = tl.Y; icon.Width = width; icon.Height = height;
                icons.Add(icon);
            }
        } catch {
        } finally {
            if (local != IntPtr.Zero) Marshal.FreeHGlobal(local);
            if (remote != IntPtr.Zero) VirtualFreeEx(process, remote, UIntPtr.Zero, 0x8000u);
            CloseHandle(process);
        }
        return icons;
    }
}
"@

$BM_CLICK = 0x00F5
$WM_SETTEXT = 0x000C
$WM_MOUSEMOVE = 0x0200
$WM_LBUTTONDOWN = 0x0201
$WM_LBUTTONUP = 0x0202
$WM_RBUTTONDOWN = 0x0204
$WM_RBUTTONUP = 0x0205
$WM_MBUTTONDOWN = 0x0207
$WM_MBUTTONUP = 0x0208
$WM_MOUSEWHEEL = 0x020A
$WM_MOUSEHWHEEL = 0x020E
$WM_KEYDOWN = 0x0100
$WM_KEYUP = 0x0101
$WM_CHAR = 0x0102
$EM_SETSEL = 0x00B1
$EM_REPLACESEL = 0x00C2
$GWL_STYLE = -16
$ES_READONLY = 0x0800

# Screenshot coordinates, UIA bounding rectangles and the windowBounds recorded in
# the operation file are physical pixels, while a DPI-unaware PowerShell process
# reports virtualized metrics from GetSystemMetrics/GetWindowRect. That mismatch
# makes the capturable-window checks reject windows sitting outside the
# virtualized screen and shifts every screenshot coordinate, so pin the process to
# the physical coordinate space before any bounds check runs.
$DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = [IntPtr](-4)
try { [void][OCUWin32]::SetProcessDpiAwarenessContext($DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2) } catch { }
# The host may already have selected process awareness. A thread override must
# succeed; silently using virtualized coordinates can target another location.
$previousDpi = [OCUWin32]::SetThreadDpiAwarenessContext($DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
if ($previousDpi -eq [IntPtr]::Zero -or
    [OCUWin32]::GetAwarenessFromDpiAwarenessContext([OCUWin32]::GetThreadDpiAwarenessContext()) -ne 2) {
    throw "Cannot establish per-monitor physical coordinates for the Windows bridge."
}

# Real system input is a deliberate opt-in: it moves the user's pointer and can
# change foreground focus, so the default Windows path stays on UIA patterns and
# Win32 window messages.
$MOUSEEVENTF_LEFTDOWN = 0x0002
$MOUSEEVENTF_LEFTUP = 0x0004
$MOUSEEVENTF_RIGHTDOWN = 0x0008
$MOUSEEVENTF_RIGHTUP = 0x0010
$MOUSEEVENTF_MIDDLEDOWN = 0x0020
$MOUSEEVENTF_MIDDLEUP = 0x0040
$MOUSEEVENTF_WHEEL = 0x0800
$MOUSEEVENTF_HWHEEL = 0x1000

function Test-EnvFlagEnabled([string]$name) {
    $value = [Environment]::GetEnvironmentVariable($name)
    if ([string]::IsNullOrWhiteSpace($value)) {
        return $false
    }
    $normalized = $value.Trim().ToLowerInvariant()
    return @("1", "true", "yes", "on") -contains $normalized
}

function New-Frame($x, $y, $width, $height) {
    if ($width -lt 0 -or $height -lt 0) {
        return $null
    }
    [pscustomobject]@{
        x = [double]$x
        y = [double]$y
        width = [double]$width
        height = [double]$height
    }
}

function ConvertTo-LParam([int]$x, [int]$y) {
    $packed = (($y -band 0xffff) -shl 16) -bor ($x -band 0xffff)
    [IntPtr]$packed
}

function ConvertTo-WheelWParam([int]$delta) {
    $packed = (($delta -band 0xffff) -shl 16)
    [IntPtr]$packed
}

function Get-WindowRectFrame([IntPtr]$hwnd) {
    $rect = New-Object OCUWin32+RECT
    if ([OCUWin32]::GetWindowRect($hwnd, [ref]$rect)) {
        return New-Frame $rect.Left $rect.Top ($rect.Right - $rect.Left) ($rect.Bottom - $rect.Top)
    }
    return $null
}

function Get-VirtualScreenFrame {
    $x = [OCUWin32]::GetSystemMetrics(76)
    $y = [OCUWin32]::GetSystemMetrics(77)
    $width = [OCUWin32]::GetSystemMetrics(78)
    $height = [OCUWin32]::GetSystemMetrics(79)
    if ($width -le 0 -or $height -le 0) {
        return $null
    }
    return New-Frame $x $y $width $height
}

function Test-FrameIntersectsVirtualScreen($frame) {
    if ($null -eq $frame) {
        return $false
    }
    $virtualScreen = Get-VirtualScreenFrame
    if ($null -eq $virtualScreen) {
        return $false
    }
    return (
        $frame.x -lt ($virtualScreen.x + $virtualScreen.width) -and
        ($frame.x + $frame.width) -gt $virtualScreen.x -and
        $frame.y -lt ($virtualScreen.y + $virtualScreen.height) -and
        ($frame.y + $frame.height) -gt $virtualScreen.y
    )
}

function Test-CapturableFrame($frame) {
    if ($null -eq $frame) {
        return $false
    }
    if ($frame.width -lt $MinimumScreenshotDimension -or $frame.height -lt $MinimumScreenshotDimension) {
        return $false
    }
    if (($frame.width * $frame.height) -lt $MinimumScreenshotArea) {
        return $false
    }
    return Test-FrameIntersectsVirtualScreen $frame
}

function Get-CapturableWindowFrame([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) {
        return $null
    }
    if (-not [OCUWin32]::IsWindowVisible($hwnd) -or [OCUWin32]::IsIconic($hwnd)) {
        return $null
    }
    try {
        [int]$cloaked = 0
        $result = [OCUWin32]::DwmGetWindowAttribute($hwnd, 14, [ref]$cloaked, 4)
        if ($result -ne 0 -or $cloaked -ne 0) {
            return $null
        }
    } catch {
        # An unknown DWM visibility state is not a trustworthy screenshot
        # source. Keep the accessibility tree, but fail closed for the image.
        return $null
    }
    $frame = Get-WindowRectFrame $hwnd
    if (-not (Test-CapturableFrame $frame)) {
        return $null
    }
    return $frame
}

function Get-ElementFrame($element, $windowBounds) {
    try {
        $rect = $element.Current.BoundingRectangle
        if ($rect.IsEmpty -or $rect.Width -le 0 -or $rect.Height -le 0) {
            return $null
        }
        if ($null -ne $windowBounds) {
            return New-Frame ($rect.X - $windowBounds.x) ($rect.Y - $windowBounds.y) $rect.Width $rect.Height
        }
        return New-Frame $rect.X $rect.Y $rect.Width $rect.Height
    } catch {
        return $null
    }
}

function Get-ScreenPoint($localFrame, $windowBounds) {
    Assert-UsableWindowBounds $windowBounds
    if ($null -eq $localFrame) {
        throw "No usable element frame is available for screenshot-coordinate input."
    }
    [pscustomobject]@{
        x = [int][math]::Round($windowBounds.x + $localFrame.x + ($localFrame.width / 2))
        y = [int][math]::Round($windowBounds.y + $localFrame.y + ($localFrame.height / 2))
    }
}

# Set while an action targets a popup (a menu or dropdown list): popups are often below the size an app window
# needs for a screenshot, so they are held to the visibility check that found them instead.
$script:PopupTargetHwnd = [IntPtr]::Zero

function Test-PopupTarget([IntPtr]$hwnd) {
    return [long]$script:PopupTargetHwnd -ne 0 -and [long]$hwnd -eq [long]$script:PopupTargetHwnd
}

function Get-TargetWindowFrame([IntPtr]$hwnd) {
    if (Test-PopupTarget $hwnd) { return Get-VisiblePopupFrame $hwnd }
    return Get-CapturableWindowFrame $hwnd
}

function Assert-UsableWindowBounds($windowBounds) {
    if ([long]$script:PopupTargetHwnd -ne 0 -and $null -ne $windowBounds -and $windowBounds.width -ge 20 -and $windowBounds.height -ge 20 -and (Test-FrameIntersectsVirtualScreen $windowBounds)) {
        return
    }
    if (-not (Test-CapturableFrame $windowBounds)) {
        throw "No usable screenshot coordinates are available. Restore a visible, non-minimized, on-screen window and run get_app_state again."
    }
}

function Test-GlobalPointerFallbackEnabled {
    return (Test-EnvFlagEnabled "OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS")
}

function Assert-GlobalInputTarget([IntPtr]$hwnd, [bool]$AllowActivation = $true) {
    if (-not (Test-GlobalPointerFallbackEnabled)) { throw "Global input requires OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1" }
    if ($null -eq (Get-TargetWindowFrame $hwnd)) { throw "Global input requires a visible, usable target window. Run get_app_state again." }
    if ([OCUWin32]::GetForegroundWindow() -ne $hwnd -and $AllowActivation) {
        [void][OCUWin32]::SetForegroundWindow($hwnd)
        Start-Sleep -Milliseconds 100
    }
    if ([OCUWin32]::GetForegroundWindow() -ne $hwnd) {
        throw "Global input refused: target window is not foreground. Activate the target and observe it again."
    }
}

function Assert-CurrentWindowBounds([IntPtr]$hwnd, $expected) {
    Assert-UsableWindowBounds $expected
    $current = Get-TargetWindowFrame $hwnd
    foreach ($field in @("x", "y", "width", "height")) {
        if ($null -eq $current -or [double]$current.$field -ne [double]$expected.$field) {
            throw "Window geometry changed; run get_app_state before coordinate input."
        }
    }
}

function Assert-GlobalPointerTarget([IntPtr]$hwnd, [int]$x, [int]$y, $bounds, [bool]$AllowActivation = $true) {
    Assert-CurrentWindowBounds $hwnd $bounds
    if ($x -lt $bounds.x -or $y -lt $bounds.y -or $x -ge ($bounds.x + $bounds.width) -or $y -ge ($bounds.y + $bounds.height)) {
        throw "Global input point is outside the observed target window."
    }
    Assert-GlobalInputTarget $hwnd $AllowActivation
    $point = New-Object OCUWin32+POINT
    $point.X = $x; $point.Y = $y
    $hit = [OCUWin32]::WindowFromPoint($point)
    if ($hit -eq [IntPtr]::Zero -or [OCUWin32]::GetAncestor($hit, 2) -ne $hwnd) {
        throw "Global input refused: point is covered by another window."
    }
}

function Resolve-GlobalElementPoint($element, $record, $bounds) {
    if ($null -eq $element -or @($record.runtimeId).Count -eq 0 -or
        -not (Same-RuntimeId @($element.GetRuntimeId()) @($record.runtimeId))) {
        throw "Observed element is no longer available; run get_app_state before physical input."
    }
    $current = Get-ElementFrame $element $bounds
    foreach ($field in @("x", "y", "width", "height")) {
        if ($null -eq $current -or $null -eq $record.frame -or
            [math]::Abs([double]$current.$field - [double]$record.frame.$field) -gt 1) {
            throw "Element geometry changed; run get_app_state before physical input."
        }
    }
    return Get-ScreenPoint $current $bounds
}

function Send-GlobalMouseMove([IntPtr]$hwnd, [int]$x, [int]$y, $bounds, [bool]$AllowActivation = $true) {
    Assert-GlobalPointerTarget $hwnd $x $y $bounds $AllowActivation
    if (-not [OCUWin32]::SetCursorPos($x, $y)) { throw "SetCursorPos failed" }
    Assert-GlobalPointerTarget $hwnd $x $y $bounds $false
}

function Send-GlobalMouseClick([IntPtr]$hwnd, [int]$screenX, [int]$screenY, [string]$button, [int]$count, $bounds) {
    if ($button -notin @("left", "right", "middle")) { throw "Unsupported global mouse button: $button" }
    if ($count -lt 1 -or $count -gt 3) { throw "Global click_count must be between 1 and 3." }
    $down = $MOUSEEVENTF_LEFTDOWN; $up = $MOUSEEVENTF_LEFTUP; $virtualKey = 1
    if ($button -eq "right") { $down = $MOUSEEVENTF_RIGHTDOWN; $up = $MOUSEEVENTF_RIGHTUP; $virtualKey = 2 }
    elseif ($button -eq "middle") { $down = $MOUSEEVENTF_MIDDLEDOWN; $up = $MOUSEEVENTF_MIDDLEUP; $virtualKey = 4 }
    if ([OCUWin32]::GetAsyncKeyState($virtualKey) -lt 0) { throw "Mouse button is already held; global input refused." }
    Send-GlobalMouseMove $hwnd $screenX $screenY $bounds
    for ($i = 0; $i -lt [math]::Max(1, $count); $i++) {
        Assert-GlobalPointerTarget $hwnd $screenX $screenY $bounds $false
        try {
            [OCUWin32]::MouseInput($down, 0)
            Start-Sleep -Milliseconds 30
        } finally { [OCUWin32]::MouseInput($up, 0) }
        Start-Sleep -Milliseconds 60
    }
}

function Send-MouseClick([IntPtr]$hwnd, [int]$screenX, [int]$screenY, [string]$button, [int]$count, $bounds, [switch]$OwnedDialog, [switch]$DisableSafetyGuards) {
    if (-not $DisableSafetyGuards) { Assert-CurrentWindowBounds $hwnd $bounds }
    if ($button -notin @("", "left", "right", "middle")) { throw "Unsupported posted mouse button '$button'." }
    if ($count -lt 1 -or $count -gt 3) { throw "Click count must be between 1 and 3." }
    $target = [OCUWin32]::ClickTarget($hwnd, $screenX, $screenY)
    # A native dialog button can ignore posted mouse events but still handle its
    # button message. ClickTarget has checked the current coordinates and restricted
    # the recipient to enabled windows within this dialog and process.
    if ($OwnedDialog -and $count -eq 1 -and $button -in @("", "left") -and
        $target -ne $hwnd -and [OCUWin32]::ClassName($target) -eq "Button") {
        if (-not [OCUWin32]::PostMessage($target, $BM_CLICK, [IntPtr]::Zero, [IntPtr]::Zero)) {
            throw "The file dialog button could not be clicked."
        }
        return
    }
    $point = New-Object OCUWin32+POINT
    $point.X = $screenX
    $point.Y = $screenY
    if (-not [OCUWin32]::ScreenToClient($target, [ref]$point)) { throw "ScreenToClient failed for click target." }
    $lParam = ConvertTo-LParam $point.X $point.Y

    $down = $WM_LBUTTONDOWN
    $up = $WM_LBUTTONUP
    $downFlag = 0x0001
    if ($button -eq "right") {
        $down = $WM_RBUTTONDOWN
        $up = $WM_RBUTTONUP
        $downFlag = 0x0002
    } elseif ($button -eq "middle") {
        $down = $WM_MBUTTONDOWN
        $up = $WM_MBUTTONUP
        $downFlag = 0x0010
    }

    $repeat = [math]::Max(1, $count)
    for ($i = 0; $i -lt $repeat; $i++) {
        if (-not $DisableSafetyGuards) {
            Assert-CurrentWindowBounds $hwnd $bounds
            if ([OCUWin32]::ClickTarget($hwnd, $screenX, $screenY) -ne $target) { throw "Click target changed; observe again." }
            # A child can move inside an unchanged top-level window, retaining its HWND.
            $currentPoint = New-Object OCUWin32+POINT
            $currentPoint.X = $screenX
            $currentPoint.Y = $screenY
            if (-not [OCUWin32]::ScreenToClient($target, [ref]$currentPoint) -or
                $currentPoint.X -ne $point.X -or $currentPoint.Y -ne $point.Y) {
                throw "Click target geometry changed; observe again."
            }
        }
        if (-not [OCUWin32]::PostMessage($target, $WM_MOUSEMOVE, [IntPtr]::Zero, $lParam)) { throw "PostMessage mouse move delivery failed." }
        try {
            if (-not [OCUWin32]::PostMessage($target, $down, [IntPtr]$downFlag, $lParam)) { throw "PostMessage mouse down delivery failed." }
            Start-Sleep -Milliseconds 35
        } finally {
            if (-not [OCUWin32]::PostMessage($target, $up, [IntPtr]::Zero, $lParam)) { throw "PostMessage mouse up delivery failed." }
        }
        Start-Sleep -Milliseconds 50
    }
}

function Send-Drag([IntPtr]$hwnd, [int]$fromX, [int]$fromY, [int]$toX, [int]$toY, $bounds, [switch]$DisableSafetyGuards) {
    if (Test-GlobalPointerFallbackEnabled) {
        Assert-GlobalPointerTarget $hwnd $toX $toY $bounds
        if ([OCUWin32]::GetAsyncKeyState(1) -lt 0) { throw "Mouse button is already held; global input refused." }
        Send-GlobalMouseMove $hwnd $fromX $fromY $bounds
        try {
            [OCUWin32]::MouseInput($MOUSEEVENTF_LEFTDOWN, 0)
            for ($i = 1; $i -le 12; $i++) {
                $x = [int][math]::Round($fromX + (($toX - $fromX) * $i / 12))
                $y = [int][math]::Round($fromY + (($toY - $fromY) * $i / 12))
                Send-GlobalMouseMove $hwnd $x $y $bounds $false
                Start-Sleep -Milliseconds 20
            }
        } finally { [OCUWin32]::MouseInput($MOUSEEVENTF_LEFTUP, 0) }
        return
    }
    if (-not $DisableSafetyGuards) { Assert-CurrentWindowBounds $hwnd $bounds }
    # A pressed button keeps the window under the start point for the whole drag
    # (mouse capture), so every message goes to that child in its client coordinates.
    $target = [OCUWin32]::ClickTarget($hwnd, $fromX, $fromY)
    $start = New-Object OCUWin32+POINT
    $start.X = $fromX
    $start.Y = $fromY
    $end = New-Object OCUWin32+POINT
    $end.X = $toX
    $end.Y = $toY
    if (-not [OCUWin32]::ScreenToClient($target, [ref]$start) -or -not [OCUWin32]::ScreenToClient($target, [ref]$end)) {
        throw "ScreenToClient failed for drag target."
    }

    $steps = 12
    $startParam = ConvertTo-LParam $start.X $start.Y
    if (-not [OCUWin32]::PostMessage($target, $WM_MOUSEMOVE, [IntPtr]::Zero, $startParam)) { throw "PostMessage mouse move delivery failed." }
    try {
        if (-not [OCUWin32]::PostMessage($target, $WM_LBUTTONDOWN, [IntPtr]1, $startParam)) { throw "PostMessage mouse down delivery failed." }
        for ($i = 1; $i -le $steps; $i++) {
            $x = [int][math]::Round($start.X + (($end.X - $start.X) * $i / $steps))
            $y = [int][math]::Round($start.Y + (($end.Y - $start.Y) * $i / $steps))
            if (-not [OCUWin32]::PostMessage($target, $WM_MOUSEMOVE, [IntPtr]1, (ConvertTo-LParam $x $y))) { throw "PostMessage mouse move delivery failed." }
            Start-Sleep -Milliseconds 20
        }
    } finally {
        if (-not [OCUWin32]::PostMessage($target, $WM_LBUTTONUP, [IntPtr]::Zero, (ConvertTo-LParam $end.X $end.Y))) { throw "PostMessage mouse up delivery failed." }
    }
}

function Send-Scroll([IntPtr]$hwnd, [int]$screenX, [int]$screenY, [string]$direction, [double]$pages, $bounds, [switch]$DisableSafetyGuards) {
    if (Test-GlobalPointerFallbackEnabled) {
        Send-GlobalMouseMove $hwnd $screenX $screenY $bounds
        $delta = [int][math]::Round(120 * $pages)
        if ($direction -eq "down" -or $direction -eq "left") { $delta = -1 * $delta }
        $message = $MOUSEEVENTF_WHEEL
        if ($direction -eq "left" -or $direction -eq "right") { $message = $MOUSEEVENTF_HWHEEL }
        Assert-GlobalPointerTarget $hwnd $screenX $screenY $bounds $false
        [OCUWin32]::MouseInput($message, $delta)
        Start-Sleep -Milliseconds 120
        return
    }
    # WM_MOUSEWHEEL / WM_MOUSEHWHEEL carry screen coordinates, unlike clicks.
    $lParam = ConvertTo-LParam $screenX $screenY
    $delta = [int][math]::Round(120 * $pages)
    $message = $WM_MOUSEWHEEL
    if ($direction -eq "down" -or $direction -eq "left") {
        $delta = -1 * $delta
    }
    if ($direction -eq "left" -or $direction -eq "right") {
        $message = $WM_MOUSEHWHEEL
    }
    if (-not [OCUWin32]::PostMessage($hwnd, $message, (ConvertTo-WheelWParam $delta), $lParam)) {
        throw "PostMessage wheel delivery failed."
    }
}

# A key typed on the keyboard reaches the control with keyboard focus, not the top-level window, which often
# ignores key messages (a Win32 edit control's parent frame does). Posted keys go to the same control when its
# thread reports one inside the target window, and to the window itself otherwise, as before.
function Get-PostedKeyTarget([IntPtr]$hwnd) {
    $focus = [OCUWin32]::FocusedWindow($hwnd)
    if ($focus -ne [IntPtr]::Zero -and ($focus -eq $hwnd -or [OCUWin32]::IsChild($hwnd, $focus))) {
        return $focus
    }
    return $hwnd
}

function Get-RealtimeFocusedAutomationElement {
    try { return [Windows.Automation.AutomationElement]::FocusedElement } catch { return $null }
}

function Throw-RealtimeElementEnterStale {
    Throw-DesktopDomainError "action/stale_target" "The focused element changed or could not be verified before key dispatch; observe the window again. Nothing was sent."
}

# Bare Enter posted to a UIA element must still be delivered to that element
# after focus/window changes between observation and dispatch.
function Assert-RealtimeElementEnterTarget($process, $element, $record, [IntPtr]$hwnd, [IntPtr]$keyTarget) {
    $ok = $false
    if ($null -ne $process -and $null -ne $element -and $null -ne $record -and
        $hwnd -ne [IntPtr]::Zero -and $keyTarget -ne [IntPtr]::Zero) {
        $expectedRoot = $hwnd
        $hwndRoot = [OCUWin32]::GetAncestor($hwnd, 2)
        if ($hwndRoot -ne [IntPtr]::Zero) { $expectedRoot = $hwndRoot }
        $targetRoot = $keyTarget
        $keyTargetRoot = [OCUWin32]::GetAncestor($keyTarget, 2)
        if ($keyTargetRoot -ne [IntPtr]::Zero) { $targetRoot = $keyTargetRoot }
        $foregroundRoot = Get-DesktopForegroundRootId
        if ($foregroundRoot -eq [long]$expectedRoot -and [long]$targetRoot -eq [long]$expectedRoot) {
            try {
                $expectedPid = [int]$process.Id
                $focused = Get-RealtimeFocusedAutomationElement
                if ($expectedPid -gt 0 -and $null -ne $focused) {
                    $focusedCurrent = $focused.Current
                    $elementCurrent = $element.Current
                    $focusedRuntimeId = @($focused.GetRuntimeId())
                    $elementRuntimeId = @($element.GetRuntimeId())
                    $recordRuntimeId = @($record.runtimeId)
                    if ([int]$focusedCurrent.ProcessId -eq $expectedPid -and
                        [int]$elementCurrent.ProcessId -eq $expectedPid -and
                        $focusedRuntimeId.Count -gt 0 -and
                        (Same-RuntimeId $focusedRuntimeId $elementRuntimeId) -and
                        (Same-RuntimeId $elementRuntimeId $recordRuntimeId) -and
                        $focusedCurrent.ControlType.ProgrammaticName -ceq $record.controlType -and
                        ([string]$focusedCurrent.AutomationId) -ceq ([string]$record.automationId) -and
                        -not [string]::IsNullOrEmpty($record.nameDigest) -and
                        (Get-NameDigest $focusedCurrent.Name) -ceq $record.nameDigest -and
                        [bool]$focusedCurrent.HasKeyboardFocus -and
                        [bool]$elementCurrent.HasKeyboardFocus -and
                        -not (Test-PasswordElement $focused) -and
                        -not (Test-PasswordElement $element)) {
                        $ok = $true
                    }
                }
            } catch { $ok = $false }
        }
    }
    if (-not $ok) { Throw-RealtimeElementEnterStale }
}

# Edit and RichEdit controls, including WinForms' superclasses (WindowsForms10.EDIT..., WindowsForms10.RichEdit20W...).
function Test-EditWindowClass([string]$className) {
    return $className -match '(^|\.)(Edit|RichEdit\w*)(\.|$)'
}

function Send-Text([IntPtr]$hwnd, [string]$text) {
    foreach ($char in $text.ToCharArray()) {
        if (-not [OCUWin32]::PostMessage($hwnd, $WM_CHAR, [IntPtr][int][char]$char, [IntPtr]::Zero)) {
            throw "PostMessage character delivery failed."
        }
        Start-Sleep -Milliseconds 8
    }
}

function Send-TextToEditHandle([IntPtr]$hwnd, [string]$text, $element) {
    if ($hwnd -eq [IntPtr]::Zero) {
        return $false
    }

    # Preserve the receiver's selection. Once a write is attempted, do not retry
    # through WM_SETTEXT: it could replace the entire value or duplicate input.
    [void][OCUWin32]::SendMessage($hwnd, $EM_REPLACESEL, [IntPtr]1, $text)
    return $true
}

function Get-VirtualKey([string]$key) {
    $normalized = ([string]$key).Trim().ToLowerInvariant()
    $map = @{
        "return" = 0x0D; "enter" = 0x0D; "tab" = 0x09; "escape" = 0x1B; "esc" = 0x1B
        "backspace" = 0x08; "back_space" = 0x08; "delete" = 0x2E; "del" = 0x2E; "space" = 0x20; "spacebar" = 0x20
        "left" = 0x25; "up" = 0x26; "right" = 0x27; "down" = 0x28
        "home" = 0x24; "end" = 0x23; "page_up" = 0x21; "pageup" = 0x21; "prior" = 0x21; "page_down" = 0x22; "pagedown" = 0x22; "next" = 0x22
        "plus" = 0xBB; "equals" = 0xBB; "minus" = 0xBD; "comma" = 0xBC; "period" = 0xBE; "dot" = 0xBE
        "slash" = 0xBF; "backslash" = 0xDC; "semicolon" = 0xBA; "quote" = 0xDE; "apostrophe" = 0xDE
        "bracketleft" = 0xDB; "bracketright" = 0xDD; "grave" = 0xC0
    }
    if ($map.ContainsKey($normalized)) {
        return $map[$normalized]
    }
    if ($normalized -match "^f([1-9]|1[0-2])$") {
        return 0x70 + [int]$Matches[1] - 1
    }
    if ($normalized -match "^kp_([0-9])$") {
        return 0x60 + [int]$Matches[1]
    }
    if ($normalized.Length -eq 1) {
        $code = [int][char]$normalized.ToUpperInvariant()[0]
        if (($code -ge 0x30 -and $code -le 0x39) -or ($code -ge 0x41 -and $code -le 0x5A)) {
            return $code
        }
    }
    throw "Unsupported key: $key"
}

function Resolve-KeyChordModifier([string]$name) {
    switch ($name.ToLowerInvariant()) {
        "ctrl" { return "ctrl" }
        "control" { return "ctrl" }
        "alt" { return "alt" }
        "shift" { return "shift" }
        "win" { return "win" }
        "super" { return "win" }
        "cmd" { return "win" }
        "meta" { return "win" }
    }
    return $null
}

function Get-KeyChordModifierVirtualKey([string]$name) {
    switch ($name) {
        "ctrl" { return 0x11 }
        "alt" { return 0x12 }
        "shift" { return 0x10 }
        "win" { return 0x5B }
    }
    throw "Unsupported key chord modifier."
}

# Parse a modifier chord without sending input. Modifiers are case-insensitive
# and normalized to ctrl, alt, shift, win; the final segment must be exactly one
# non-modifier base key supported by Get-VirtualKey.
function Get-KeyChord([string]$key) {
    $parts = @(([string]$key) -split '\+' | ForEach-Object { ([string]$_).Trim() })
    if ($parts.Length -lt 2) {
        throw "Key chord must include at least one modifier and one base key."
    }
    foreach ($part in $parts) {
        if ([string]::IsNullOrEmpty([string]$part)) {
            throw "Key chord contains an empty segment."
        }
    }
    $seen = @{}
    for ($i = 0; $i -lt $parts.Length - 1; $i++) {
        $part = [string]$parts[$i]
        if ([string]::IsNullOrEmpty($part)) {
            throw "Key chord contains an empty segment."
        }
        $modifier = Resolve-KeyChordModifier $part
        if ($null -eq $modifier) {
            throw "Unsupported or misplaced key chord modifier."
        }
        if ($seen.ContainsKey($modifier)) {
            throw "Duplicate key chord modifier."
        }
        $seen[$modifier] = $true
    }
    $baseToken = [string]$parts[$parts.Length - 1]
    if ([string]::IsNullOrEmpty($baseToken)) {
        throw "Key chord contains an empty base key."
    }
    if ($null -ne (Resolve-KeyChordModifier $baseToken)) {
        throw "Key chord requires exactly one non-modifier base key."
    }
    $baseVk = Get-VirtualKey $baseToken
    if ($baseVk -eq 0x2E -and $seen.ContainsKey("ctrl") -and $seen.ContainsKey("alt")) {
        throw "Key chord is not injectable (secure attention sequence)."
    }
    $modifiers = New-Object System.Collections.Generic.List[int]
    foreach ($name in @("ctrl", "alt", "shift", "win")) {
        if ($seen.ContainsKey($name)) {
            $modifiers.Add([int](Get-KeyChordModifierVirtualKey $name))
        }
    }
    return [pscustomobject]@{
        Modifiers = [int[]]$modifiers.ToArray()
        BaseKey   = [int]$baseVk
    }
}

function Assert-KeyChordForeground([IntPtr]$hwnd) {
    $foreground = [OCUWin32]::GetForegroundWindow()
    if ($foreground -eq [IntPtr]::Zero) {
        throw "Key chord input refused: no window is in the foreground."
    }
    $foregroundRoot = [OCUWin32]::GetAncestor($foreground, 2)
    if ($foregroundRoot -eq [IntPtr]::Zero) { $foregroundRoot = $foreground }
    if ($foreground -ne $hwnd -and $foregroundRoot -ne $hwnd) {
        throw "Key chord input refused: target window is not the foreground window. Focus it and observe it again."
    }
}

# One-time pre-injection validation for the dedicated chord path: target
# window is visible/usable, responsive, integrity/UIPI compatible (including a
# hosted app's frame/content processes), and currently foreground.
function Assert-KeyChordTarget([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) {
        throw "Key chord input refused: target window is unavailable."
    }
    if ($null -eq (Get-TargetWindowFrame $hwnd)) {
        throw "Key chord input requires a visible, non-minimized target window. Observe it again before sending a chord."
    }
    $process = Get-AppWindows -IncludeOwned | Where-Object { [long]$_.MainWindowHandle -eq [long]$hwnd } | Select-Object -First 1
    if ($null -ne $process) {
        Assert-InputAllowed $process
    } else {
        [uint32]$targetPid = 0
        [void][OCUWin32]::GetWindowThreadProcessId($hwnd, [ref]$targetPid)
        $own = [OCUWin32]::IntegrityLevel([uint32]$PID)
        if ($targetPid -eq 0 -or $own -lt 0) {
            throw "Cannot verify target process integrity levels; no key chord input was sent."
        }
        $target = [OCUWin32]::IntegrityLevel($targetPid)
        if ($target -lt 0) {
            throw "Cannot verify target process integrity levels; no key chord input was sent."
        }
        if ($target -gt $own) {
            throw "Key chord input refused: the target window runs elevated, at a higher integrity level than Open Computer Use. No input was sent."
        }
    }
    $name = if ($null -ne $process) { [string]$process.ProcessName } else { "Target window" }
    try {
        Assert-WindowResponds $hwnd $name
        if ($null -ne $process -and $process.Hosted) {
            Assert-WindowResponds ([IntPtr]$process.ContentWindowHandle) $name
        }
    } catch {
        throw "$name is not responding or cannot be probed; no key chord input was sent. Observe the window again."
    }
    Assert-KeyChordForeground $hwnd
}

# Recheck identity and foreground before every individual key event.
function Assert-KeyChordEventTarget([IntPtr]$hwnd, [uint32]$expectedPid) {
    if ($null -eq (Get-TargetWindowFrame $hwnd)) {
        throw "Key chord input aborted: target window is no longer visible or usable."
    }
    [uint32]$currentPid = 0
    [void][OCUWin32]::GetWindowThreadProcessId($hwnd, [ref]$currentPid)
    if ($currentPid -eq 0 -or $currentPid -ne $expectedPid) {
        throw "Key chord input aborted: target window process changed."
    }
    Assert-KeyChordForeground $hwnd
}

# Dedicated hardware-level modifier chord injection. This path is only used for
# realtime press_key chords (method auto); generic global methods remain gated.
function Send-KeyChord([IntPtr]$hwnd, [string]$key, [switch]$DisableSafetyGuards) {
    $chord = Get-KeyChord $key
    $modifierKeys = @($chord.Modifiers)
    $baseKey = [int]$chord.BaseKey
    if (-not $DisableSafetyGuards) {
        Assert-KeyChordTarget $hwnd
        $sequence = @($modifierKeys) + @($baseKey)
        foreach ($vk in $sequence) {
            if ([OCUWin32]::GetAsyncKeyState([int]$vk) -lt 0) {
                throw "Requested key or modifier is already held; key chord input refused."
            }
        }
    }
    [uint32]$targetPid = 0
    [void][OCUWin32]::GetWindowThreadProcessId($hwnd, [ref]$targetPid)
    if (-not $DisableSafetyGuards -and $targetPid -eq 0) {
        throw "Key chord input refused: target window process is unavailable."
    }
    $pressed = New-Object System.Collections.Generic.List[int]
    $primaryError = $null
    $foregroundChanged = $false
    try {
        foreach ($modifierKey in $modifierKeys) {
            if (-not $DisableSafetyGuards) { Assert-KeyChordEventTarget $hwnd $targetPid }
            [OCUWin32]::KeyInput([int]$modifierKey, $false)
            $pressed.Add([int]$modifierKey)
            Start-Sleep -Milliseconds 15
        }
        if (-not $DisableSafetyGuards) { Assert-KeyChordEventTarget $hwnd $targetPid }
        [OCUWin32]::KeyInput($baseKey, $false)
        $pressed.Add($baseKey)
        Start-Sleep -Milliseconds 30
        if (-not $DisableSafetyGuards) {
            try {
                Assert-KeyChordEventTarget $hwnd $targetPid
            } catch {
                # The chord is already fully injected here, so the check cannot
                # prevent misdirected input. Report the observation instead of
                # turning a completed delivery into a failure.
                $foregroundChanged = $true
            }
        }
    } catch {
        $primaryError = $_
    } finally {
        $releaseErrors = New-Object System.Collections.Generic.List[string]
        for ($i = $pressed.Count - 1; $i -ge 0; $i--) {
            try {
                [OCUWin32]::KeyInput($pressed[$i], $true)
            } catch {
                $releaseErrors.Add($_.Exception.Message)
            }
        }
        if ($releaseErrors.Count -gt 0) {
            $message = "Key chord release failed: " + ($releaseErrors -join '; ')
            if ($null -ne $primaryError) { $message = "$($primaryError.Exception.Message); $message" }
            throw $message
        }
        if ($null -ne $primaryError) { throw $primaryError }
    }
    return [pscustomobject]@{ delivered = 'delivered'; foregroundChanged = $foregroundChanged }
}

function Send-Key([IntPtr]$hwnd, [string]$key, [string]$method = "auto", [switch]$RealtimeChord, [scriptblock]$VerifyPostTarget = $null, [switch]$DisableSafetyGuards) {
    if ($method -eq "global") {
        $parts = $key -split "\+"
        # Resolve and validate the entire chord before any key goes down.
        $vk = Get-VirtualKey $parts[-1]
        $modifiers = New-Object System.Collections.Generic.List[int]
        foreach ($part in $parts[0..([math]::Max(0, $parts.Length - 2))]) {
            if ($parts.Length -eq 1) { break }
            $modifier = switch ($part.ToLowerInvariant()) {
                "ctrl" { 0x11 }; "control" { 0x11 }; "shift" { 0x10 }; "alt" { 0x12 }
                "super" { 0x5B }; "win" { 0x5B }; "cmd" { 0x5B }
                default { throw "Unsupported key modifier: $part" }
            }
            if (-not $modifiers.Contains($modifier)) { $modifiers.Add($modifier) }
        }
        $keys = @($modifiers.ToArray()) + @($vk)
        foreach ($item in $keys) {
            if ([OCUWin32]::GetAsyncKeyState($item) -lt 0) { throw "Requested key is already held; global input refused." }
        }
        Assert-GlobalInputTarget $hwnd
        $pressed = New-Object System.Collections.Generic.List[int]
        try {
            foreach ($item in $keys) {
                Assert-GlobalInputTarget $hwnd $false
                $pressed.Add($item)
                [OCUWin32]::KeyInput($item, $false)
            }
            Start-Sleep -Milliseconds 30
        } finally {
            $cleanupErrors = @()
            for ($i = $pressed.Count - 1; $i -ge 0; $i--) {
                try { [OCUWin32]::KeyInput($pressed[$i], $true) } catch { $cleanupErrors += $_ }
            }
            if ($cleanupErrors.Count -gt 0) { throw "Global key release failed: $($cleanupErrors -join '; ')" }
        }
        return
    }
    # Realtime modifier chords use the dedicated hardware-level chord path.
    # Only explicit realtime auto calls opt in; generic global methods and
    # legacy compatibility press_key auto behavior keep their existing gates.
    if ($RealtimeChord -and $method -eq "auto" -and $key.Contains("+")) {
        return (Send-KeyChord $hwnd $key -DisableSafetyGuards:$DisableSafetyGuards)
    }
    # Apps read Ctrl, Shift and Alt from the keyboard state, which posted messages do not change, so a posted
    # ctrl+a arrives as a plain "a".
    if ($key.Length -gt 1 -and $key.Contains("+")) {
        throw "Window messages cannot carry modifier keys, so '$key' would arrive as its last key alone. Use key_method=global (requires OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1)."
    }
    $vk = Get-VirtualKey $key
    $target = Get-PostedKeyTarget $hwnd
    if ($null -ne $VerifyPostTarget) { & $VerifyPostTarget $target }
    if (-not [OCUWin32]::PostMessage($target, $WM_KEYDOWN, [IntPtr]$vk, [IntPtr]::Zero)) { throw "PostMessage key delivery failed." }
    try { Start-Sleep -Milliseconds 25 }
    finally {
        if (-not [OCUWin32]::PostMessage($target, $WM_KEYUP, [IntPtr]$vk, [IntPtr]::Zero)) { throw "PostMessage key release failed." }
    }
}

# UIPI can block input to higher-integrity processes; SendInput cannot identify that cause.
# For hosted windows, both the content process and the frame host must be allowed.
function Assert-InputAllowed($process) {
    $own = [OCUWin32]::IntegrityLevel([uint32]$PID)
    $targets = @([uint32]$process.Id)
    if ($process.Hosted) { $targets += [uint32]$process.HostProcessId }
    foreach ($targetId in $targets) {
        $target = [OCUWin32]::IntegrityLevel($targetId)
        if ($targetId -eq 0 -or $target -lt 0 -or $own -lt 0) {
            throw "Cannot verify process integrity levels; no input was sent. Check that the target is still running and accessible, then observe it again."
        }
        if ($target -gt $own) {
            throw "$($process.ProcessName) or its window host runs elevated, at a higher integrity level than Open Computer Use. No input was sent. Run the app without elevation, or run Open Computer Use elevated."
        }
    }
}

function Resolve-App([string]$query, [switch]$NoLaunch, [switch]$SkipModal) {
    $normalized = $query.Trim()
    if ([string]::IsNullOrWhiteSpace($normalized)) { throw "app query must not be empty" }
    $processQuery = $normalized
    if ($processQuery.EndsWith(".exe", [System.StringComparison]::OrdinalIgnoreCase)) {
        $processQuery = $processQuery.Substring(0, $processQuery.Length - 4)
    }
    $windows = @(Get-AppWindows)
    $pidValue = 0
    $isPid = [int]::TryParse($normalized, [ref]$pidValue)
    $match = $null
    # A numeric PID is an identity, never a fallback title or executable name.
    if ($isPid) {
        $match = $windows | Where-Object { $_.Id -eq $pidValue } | Select-Object -First 1
        if ($null -eq $match) { throw "appNotFound(`"$query`")" }
    } else {
        $match = Get-TaskbarWindows $windows | Where-Object { $_.TaskbarName -ieq $normalized } | Select-Object -First 1
    }
    if ($null -eq $match -and -not $isPid) {
        foreach ($test in @(
            { $_.ProcessName -ieq $processQuery },
            { $_.MainWindowTitle -ieq $normalized },
            { ([string]$_.MainWindowTitle).IndexOf($normalized, [StringComparison]::OrdinalIgnoreCase) -ge 0 })) {
            $match = Select-AppWindow @($windows | Where-Object $test)
            if ($null -ne $match) { break }
        }
    }
    if ($null -ne $match) {
        if ($SkipModal) { return $match }
        return (Resolve-ModalWindow $match)
    }

    if (-not $NoLaunch -and (Test-EnvFlagEnabled "OPEN_COMPUTER_USE_WINDOWS_ALLOW_APP_LAUNCH")) {
        try {
            $started = Start-Process -FilePath $normalized -PassThru
            for ($i = 0; $i -lt 20; $i++) {
                Start-Sleep -Milliseconds 250
                $candidate = Get-AppWindows | Where-Object { $_.Id -eq $started.Id } | Select-Object -First 1
                if ($null -ne $candidate) {
                    return (Resolve-ModalWindow $candidate)
                }
            }
        } catch {
        }
    }

    throw "appNotFound(`"$query`")"
}

function Test-TaskbarClass([string]$className) {
    return $className -eq "Shell_TrayWnd" -or $className -eq "Shell_SecondaryTrayWnd"
}

# A process can own several visible top-level windows, and the topmost is often a 1x1 helper (explorer has many).
# Prefer the topmost window that can be captured; fall back to the topmost so element actions still resolve.
function Select-UsableWindow($windowList) {
    if ($windowList.Count -eq 0) { return $null }
    foreach ($candidate in $windowList) {
        if ($null -ne (Get-CapturableWindowFrame ([IntPtr]$candidate.MainWindowHandle))) { return $candidate }
    }
    return $windowList[0]
}

# An app's window for a name or title match: its topmost capturable ordinary window, else its primary taskbar,
# else another taskbar (explorer with no File Explorer window open; the always-on-top taskbars would otherwise shadow
# File Explorer), else the topmost.
function Select-AppWindow($windowList) {
    if ($windowList.Count -eq 0) { return $null }
    foreach ($group in @(
        @($windowList | Where-Object { -not (Test-TaskbarClass $_.WindowClass) }),
        @($windowList | Where-Object { $_.WindowClass -eq "Shell_TrayWnd" }),
        @($windowList | Where-Object { $_.WindowClass -eq "Shell_SecondaryTrayWnd" }))) {
        foreach ($candidate in $group) {
            if ($null -ne (Get-CapturableWindowFrame ([IntPtr]$candidate.MainWindowHandle))) { return $candidate }
        }
    }
    return $windowList[0]
}

# The taskbars as app windows named "Taskbar" (the primary, Shell_TrayWnd) and "Taskbar 2", "Taskbar 3", ... for
# the other monitors' on-screen taskbars, left to right.
function Get-TaskbarWindows($windows) {
    $primary = @($windows | Where-Object { $_.WindowClass -eq "Shell_TrayWnd" } | Select-Object -First 1)
    $secondary = @($windows | Where-Object { $_.WindowClass -eq "Shell_SecondaryTrayWnd" } | ForEach-Object {
        $frame = Get-CapturableWindowFrame ([IntPtr]$_.MainWindowHandle)
        if ($null -ne $frame) { [pscustomobject]@{ Window = $_; X = $frame.x; Y = $frame.y } }
    } | Sort-Object X, Y | ForEach-Object { $_.Window })
    $number = 1
    foreach ($window in @($primary) + @($secondary)) {
        if ($null -eq $window) { continue }
        $name = if ($number -eq 1) { "Taskbar" } else { "Taskbar $number" }
        $window | Add-Member -NotePropertyName TaskbarName -NotePropertyValue $name -Force
        $window.MainWindowTitle = $name
        $window
        $number++
    }
}

# Follow disabled owners through nested modal dialogs. A cross-process hop
# requires a unique, directly owned standard dialog on this desktop.
function Resolve-ModalWindow($match) {
    if ($match.Enabled) { return $match }
    $root = $match
    $seen = @{}
    $windows = @(Get-AppWindows -IncludeOwned)
    for ($depth = 0; -not $match.Enabled; $depth++) {
        $key = [long]$match.MainWindowHandle
        if ($depth -ge 32 -or $seen.ContainsKey($key)) { throw "Modal window chain changed; observe the app again." }
        $seen[$key] = $true
        $children = @($windows | Where-Object { $_.Owner -eq $key })
        $dialog = $children | Where-Object Id -eq $match.Id | Select-Object -First 1
        if ($null -eq $dialog -and $match.Id -eq $root.Id) {
            $standardDialogs = @($children | Where-Object { $_.WindowClass -eq "#32770" -and -not $_.Hosted })
            if ($standardDialogs.Count -eq 1) { $dialog = $standardDialogs[0] }
        }
        if ($null -eq $dialog) { break }
        $match = $dialog
    }
    if ($match.Id -ne $root.Id) {
        $match | Add-Member -NotePropertyName ModalOwner -NotePropertyValue $root -Force
    }
    return $match
}

# The apps' windows as (process, window) records, topmost first: every visible top-level window without an owner.
# Process.MainWindowHandle names one window per process and misses UWP apps, whose window belongs to
# ApplicationFrameHost.exe, so another app's title could match that frame instead.
function Get-AppWindows([switch]$IncludeOwned) {
    $names = @{}
    foreach ($process in (Get-Process)) {
        $names[[uint32]$process.Id] = $process.ProcessName
    }
    foreach ($window in [OCUWin32]::TopLevelWindows()) {
        if ((-not $IncludeOwned -and $window.Owner -ne [IntPtr]::Zero) -or -not $names.ContainsKey($window.ProcessId)) {
            continue
        }
        [pscustomobject]@{
            ProcessName = $names[$window.ProcessId]
            Id = [int]$window.ProcessId
            MainWindowHandle = $window.Handle
            MainWindowTitle = $window.Title
            Enabled = $window.Enabled
            Hosted = [bool]$window.Hosted
            HostProcessId = [int]$window.HostProcessId
            ContentWindowHandle = [long]$window.ContentHandle
            WindowClass = $window.ClassName
            Owner = [long]$window.Owner
            Style = [uint32]$window.Style
            ExStyle = [uint32]$window.ExStyle
        }
    }
}

# Resolve the app independently so a title on another process cannot claim its name.
function Resolve-WindowById([string]$query, [long]$windowId) {
    $window = Get-AppWindows -IncludeOwned | Where-Object { [long]$_.MainWindowHandle -eq $windowId } | Select-Object -First 1
    if ($null -eq $window) { throw "windowNotFound($windowId): the window is closed or hidden. Run list_windows again." }
    $app = Resolve-App $query -NoLaunch -SkipModal
    if ($window.Id -eq $app.Id) { return $window }
    $modal = Resolve-ModalWindow $app
    if ([long]$modal.MainWindowHandle -eq $windowId -and $modal.Id -eq $window.Id) { return $modal }
    throw "Window $windowId belongs to $($window.ProcessName) (pid $($window.Id)), not '$query'."
}

# Windows the user just opened over an app: its menus, dropdown lists, tool windows and other popups. They are
# separate top-level windows, so the app's own UI Automation tree does not contain them.
function Test-PopupWindow($window) {
    $WS_POPUP = [uint32]2147483648; $WS_EX_TOOLWINDOW = [uint32]0x80; $WS_EX_TOPMOST = [uint32]0x8; $WS_EX_NOACTIVATE = [uint32]0x08000000
    # Tooltips, shadows, input-method windows, the desktop and the taskbars are popup-styled but are not popups.
    if ($window.WindowClass -in @("tooltips_class32", "SysShadow", "IME", "MSCTFIME UI", "Progman", "WorkerW") -or (Test-TaskbarClass $window.WindowClass)) { return $false }
    if ($window.WindowClass -in @("#32768", "ComboLBox")) { return $true }
    if (([uint32]$window.Style -band $WS_POPUP) -eq 0) { return $false }
    return ($window.Owner -ne 0) -or (([uint32]$window.ExStyle -band ($WS_EX_TOOLWINDOW -bor $WS_EX_TOPMOST -bor $WS_EX_NOACTIVATE)) -ne 0)
}

# A popup is usable when it is visible, not cloaked, on screen and at least 20 px each way. Menus are often
# below the screenshot area minimum that applies to app windows.
function Get-VisiblePopupFrame([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero -or -not [OCUWin32]::IsWindowVisible($hwnd) -or [OCUWin32]::IsIconic($hwnd)) { return $null }
    try {
        [int]$cloaked = 0
        if ([OCUWin32]::DwmGetWindowAttribute($hwnd, 14, [ref]$cloaked, 4) -ne 0 -or $cloaked -ne 0) { return $null }
    } catch { return $null }
    $frame = Get-WindowRectFrame $hwnd
    if ($null -eq $frame -or $frame.width -lt 20 -or $frame.height -lt 20 -or -not (Test-FrameIntersectsVirtualScreen $frame)) { return $null }
    return $frame
}

function Test-PopupOwner($window, [long]$targetHandle, $windowsByHandle) {
    $owner = $window.Owner
    for ($depth = 0; $owner -ne 0 -and $depth -lt 16; $depth++) {
        if ($owner -eq $targetHandle) { return $true }
        $parent = $windowsByHandle[$owner]
        if ($null -eq $parent -or $parent.Id -ne $window.Id) { return $false }
        $owner = $parent.Owner
    }
    return $false
}

function Get-PopupWindows($process) {
    $targetHandle = [long]$process.MainWindowHandle
    $windows = @(Get-AppWindows -IncludeOwned | Where-Object { $_.Id -eq $process.Id })
    $windowsByHandle = @{}
    foreach ($window in $windows) { $windowsByHandle[[long]$window.MainWindowHandle] = $window }
    return @($windows | Where-Object {
        [long]$_.MainWindowHandle -ne $targetHandle -and (Test-PopupWindow $_) -and
            (Test-PopupOwner $_ $targetHandle $windowsByHandle) -and
            $null -ne (Get-VisiblePopupFrame ([IntPtr]$_.MainWindowHandle))
    } | Select-Object -First 6)
}

function List-Windows([string]$query) {
    $entries = New-Object System.Collections.Generic.List[object]
    $app = Resolve-App $query -NoLaunch -SkipModal
    $modal = Resolve-ModalWindow $app
    $windows = @(Get-AppWindows -IncludeOwned)
    $taskbars = @{}
    foreach ($taskbar in @(Get-TaskbarWindows @($windows | Where-Object { $_.Owner -eq 0 }))) {
        $taskbars[[long]$taskbar.MainWindowHandle] = $taskbar.TaskbarName
    }
    foreach ($window in $windows) {
        if ($window.Id -ne $app.Id -and
            ($window.Id -ne $modal.Id -or $window.MainWindowHandle -ne $modal.MainWindowHandle)) { continue }
        $isPopup = Test-PopupWindow $window
        $handle = [long]$window.MainWindowHandle
        $frame = if ($isPopup) { Get-VisiblePopupFrame ([IntPtr]$handle) } else { Get-CapturableWindowFrame ([IntPtr]$handle) }
        if ($null -eq $frame) { continue }
        $kind = if ($taskbars.ContainsKey($handle)) { "taskbar" } elseif ($isPopup) { "popup" } elseif ($window.Owner -ne 0) { "owned" } else { "window" }
        $entries.Add([ordered]@{
            window_id = $handle
            title = (Limit-Text $window.MainWindowTitle 120)
            pid = [int]$window.Id
            kind = $kind
            class = [string]$window.WindowClass
            owner_window_id = [long]$window.Owner
            enabled = [bool]$window.Enabled
            bounds = @{ x = $frame.x; y = $frame.y; w = $frame.width; h = $frame.height }
        })
    }
    return (@{ windows = @($entries.ToArray()) } | ConvertTo-Json -Depth 5 -Compress)
}

# A window whose thread has stopped pumping messages holds every UI Automation call and SendMessage made on it, so
# each call would run into the bridge timeout. Two unanswered probes tell a hung window from one busy for a moment.
function Assert-WindowResponds([IntPtr]$hwnd, [string]$name) {
    if ([OCUWin32]::IsHung($hwnd, $HangProbeTimeoutMs) -and [OCUWin32]::IsHung($hwnd, $HangProbeTimeoutMs)) {
        throw "$name is not responding: its window did not answer within $(2 * $HangProbeTimeoutMs / 1000) s. Try again once it responds."
    }
}

function Get-MainElement($process) {
    if ($process.MainWindowHandle -ne 0) {
        Assert-WindowResponds ([IntPtr]$process.MainWindowHandle) $process.ProcessName
        if ($process.Hosted) { Assert-WindowResponds ([IntPtr]$process.ContentWindowHandle) $process.ProcessName }
        return [Windows.Automation.AutomationElement]::FromHandle([IntPtr]$process.MainWindowHandle)
    }
    $condition = New-Object Windows.Automation.PropertyCondition ([Windows.Automation.AutomationElement]::ProcessIdProperty), $process.Id
    $children = [Windows.Automation.AutomationElement]::RootElement.FindAll([Windows.Automation.TreeScope]::Children, $condition)
    if ($children.Count -gt 0) {
        return $children.Item(0)
    }
    throw "No top-level UI Automation window is available for $($process.ProcessName). Run the Windows runtime in the signed-in desktop session."
}

function Get-WindowBounds($process, $element) {
    $hwnd = [IntPtr]$process.MainWindowHandle
    return Get-CapturableWindowFrame $hwnd
}

function Get-PatternNames($element) {
    $names = New-Object System.Collections.Generic.List[string]
    foreach ($pattern in $element.GetSupportedPatterns()) {
        $programmatic = $pattern.ProgrammaticName
        if ($programmatic -like "InvokePatternIdentifiers.Pattern") { $names.Add("Invoke") }
        elseif ($programmatic -like "TogglePatternIdentifiers.Pattern") { $names.Add("Toggle") }
        elseif ($programmatic -like "SelectionItemPatternIdentifiers.Pattern") { $names.Add("Select") }
        elseif ($programmatic -like "ExpandCollapsePatternIdentifiers.Pattern") {
            try {
                $state = $element.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern).Current.ExpandCollapseState
                if ($state -eq [Windows.Automation.ExpandCollapseState]::Collapsed) { $names.Add("Expand") }
                elseif ($state -eq [Windows.Automation.ExpandCollapseState]::Expanded) { $names.Add("Collapse") }
            } catch {
                $names.Add("Expand")
                $names.Add("Collapse")
            }
        }
        elseif ($programmatic -like "ScrollItemPatternIdentifiers.Pattern") { $names.Add("ScrollIntoView") }
        elseif ($programmatic -like "ScrollPatternIdentifiers.Pattern") { $names.Add("Scroll") }
        elseif ($programmatic -like "ValuePatternIdentifiers.Pattern") { $names.Add("SetValue") }
    }
    if ($names.Count -gt 0) {
        return @($names | Select-Object -Unique)
    }
    return @()
}

function Get-ElementString($element, [string]$propertyName) {
    try {
        $value = $element.Current.$propertyName
        if ($null -eq $value) {
            return ""
        }
        return [string]$value
    } catch {
        return ""
    }
}

function Get-ElementInt64($element, [string]$propertyName) {
    try {
        return [int64]$element.Current.$propertyName
    } catch {
        return 0
    }
}

function Get-ElementControlTypeName($element) {
    try {
        $controlType = $element.Current.ControlType
        if ($null -eq $controlType) {
            return ""
        }
        return [string]$controlType.ProgrammaticName
    } catch {
        return ""
    }
}

function Resolve-TextLimit($Value) {
    if ($null -eq $Value) {
        return $script:DefaultTextLimit
    }
    if ($Value -is [string] -and $Value.Trim().ToLowerInvariant() -eq "max") {
        return $null
    }
    if ($Value -is [bool]) {
        return $script:DefaultTextLimit
    }
    try {
        $integer = [int]$Value
        if ($integer -gt 0) {
            return $integer
        }
    } catch {
    }
    return $script:DefaultTextLimit
}

function Limit-Text([string]$Text, $TextLimit = $script:DefaultTextLimit) {
    if ($null -eq $Text) {
        return ""
    }
    if ($null -eq $TextLimit) {
        return $Text
    }
    $effectiveTextLimit = [int]$TextLimit
    if ($Text.Length -gt $effectiveTextLimit) {
        return $Text.Substring(0, $effectiveTextLimit) + "..."
    }
    return $Text
}

# Unknown password status is not permission to read a potentially sensitive value.
function Test-PasswordElement($element) {
    try { return ($element.Current.IsPassword -ne $false) } catch { return $true }
}

function Get-ElementValue($element, $TextLimit = $script:DefaultTextLimit) {
    if (Test-PasswordElement $element) { return "" }
    try {
        $valuePattern = $element.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern)
        $value = $valuePattern.Current.Value
        if ($null -eq $value) {
            return ""
        }
        $text = [string]$value
        return Limit-Text $text $TextLimit
    } catch {
        return ""
    }
}

function Get-NameDigest([string]$name) {
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        $digest = $hash.ComputeHash([Text.Encoding]::UTF8.GetBytes($name))
        return "sha256:" + ([BitConverter]::ToString($digest) -replace '-', '').ToLowerInvariant()
    } finally { $hash.Dispose() }
}

function Get-ElementRecord($element, [int]$index, $windowBounds, $TextLimit = $script:DefaultTextLimit) {
    $frame = Get-ElementFrame $element $windowBounds
    $fullName = Get-ElementString $element "Name"
    $runtimeId = @()
    try { $runtimeId = @($element.GetRuntimeId()) } catch {}
    [pscustomobject]@{
        index = $index
        runtimeId = $runtimeId
        automationId = Get-ElementString $element "AutomationId"
        name = Limit-Text $fullName $TextLimit
        nameDigest = Get-NameDigest $fullName
        controlType = Get-ElementControlTypeName $element
        localizedControlType = Get-ElementString $element "LocalizedControlType"
        className = Get-ElementString $element "ClassName"
        value = Get-ElementValue $element $TextLimit
        nativeWindowHandle = Get-ElementInt64 $element "NativeWindowHandle"
        frame = $frame
        actions = @(Get-PatternNames $element)
    }
}

function Get-ElementTitle($record) {
    if (-not [string]::IsNullOrWhiteSpace($record.name)) {
        return $record.name
    }
    if (-not [string]::IsNullOrWhiteSpace($record.automationId)) {
        return "ID: $($record.automationId)"
    }
    return ""
}

# This cache lives only for one snapshot. Action targets are still resolved afresh.
function New-TreeCacheRequest {
    $cache = New-Object Windows.Automation.CacheRequest
    $cache.TreeScope = [Windows.Automation.TreeScope]::Element
    $cache.TreeFilter = [Windows.Automation.Condition]::TrueCondition
    foreach ($name in @('ControlType', 'IsPassword', 'IsOffscreen', 'BoundingRectangle', 'AutomationId', 'Name', 'LocalizedControlType', 'ClassName', 'NativeWindowHandle',
        'IsInvokePatternAvailable', 'IsTogglePatternAvailable', 'IsSelectionItemPatternAvailable', 'IsExpandCollapsePatternAvailable',
        'IsScrollItemPatternAvailable', 'IsScrollPatternAvailable', 'IsValuePatternAvailable')) {
        $cache.Add([Windows.Automation.AutomationElement]::($name + 'Property'))
    }
    $cache.Add([Windows.Automation.ExpandCollapsePattern]::ExpandCollapseStateProperty)
    return $cache
}

function Get-TreeRecord($element, [int]$index, $windowBounds, $TextLimit) {
    try {
        $info = $element.Cached
        $rect = $info.BoundingRectangle
        $frame = $null
        if (-not $rect.IsEmpty -and $rect.Width -gt 0 -and $rect.Height -gt 0) {
            $frame = if ($null -eq $windowBounds) { New-Frame $rect.X $rect.Y $rect.Width $rect.Height }
                     else { New-Frame ($rect.X - $windowBounds.x) ($rect.Y - $windowBounds.y) $rect.Width $rect.Height }
        }
        $actions = New-Object System.Collections.Generic.List[string]
        foreach ($pair in @(@('Invoke', 'Invoke'), @('Toggle', 'Toggle'), @('SelectionItem', 'Select'),
            @('ScrollItem', 'ScrollIntoView'), @('Scroll', 'Scroll'), @('Value', 'SetValue'))) {
            if ($element.GetCachedPropertyValue([Windows.Automation.AutomationElement]::('Is' + $pair[0] + 'PatternAvailableProperty'))) {
                $actions.Add($pair[1])
            }
        }
        if ($element.GetCachedPropertyValue([Windows.Automation.AutomationElement]::IsExpandCollapsePatternAvailableProperty)) {
            $state = $element.GetCachedPropertyValue([Windows.Automation.ExpandCollapsePattern]::ExpandCollapseStateProperty)
            if ($state -eq [Windows.Automation.ExpandCollapseState]::Collapsed) { $actions.Add('Expand') }
            elseif ($state -eq [Windows.Automation.ExpandCollapseState]::Expanded) { $actions.Add('Collapse') }
        }
        $value = ''
        if ($info.IsPassword -eq $false) {
            $value = Get-ElementValue $element $TextLimit
        }
        return [pscustomobject]@{
            index = $index
            runtimeId = @($element.GetCachedPropertyValue([Windows.Automation.AutomationElement]::RuntimeIdProperty))
            automationId = $info.AutomationId
            name = Limit-Text $info.Name $TextLimit
            nameDigest = Get-NameDigest $info.Name
            controlType = $info.ControlType.ProgrammaticName
            localizedControlType = $info.LocalizedControlType
            className = $info.ClassName
            value = $value
            nativeWindowHandle = [int64]$info.NativeWindowHandle
            frame = $frame
            actions = $actions.ToArray()
        }
    } catch {
        return Get-ElementRecord $element $index $windowBounds $TextLimit
    }
}

function Get-TreeChildren($node, [int]$limit) {
    if ($limit -le 0) {
        return [pscustomobject]@{ children = @(); truncated = ($null -ne [Windows.Automation.TreeWalker]::RawViewWalker.GetFirstChild($node)) }
    }
    $children = $node.FindAll([Windows.Automation.TreeScope]::Children, [Windows.Automation.Condition]::TrueCondition)
    $result = New-Object System.Collections.Generic.List[object]
    for ($i = 0; $i -lt [math]::Min($children.Count, $limit); $i++) { $result.Add($children.Item($i)) }
    [pscustomobject]@{ children = $result.ToArray(); truncated = ($children.Count -gt $limit) }
}

function Get-PrioritizedTree($root, [int]$MaxNodes, [int]$MaxDepth) {
    $queues = @(); $offsets = @(0, 0, 0, 0, 0)
    for ($i = 0; $i -lt 5; $i++) { $queues += ,(New-Object System.Collections.Generic.List[object]) }
    $seen = New-Object System.Collections.Generic.HashSet[string]
    $selected = New-Object System.Collections.Generic.List[object]
    $state = @{ scanned = 0; truncated = $false; limit = [math]::Max(64, [math]::Min($MaxNodes, 2500) * 4) }
    function Enqueue($node, [int]$depth, [string]$path, [bool]$inCollection) {
        if ($depth -gt $MaxDepth -or $state.scanned -ge $state.limit) { $state.truncated = $true; return }
        $state.scanned++
        if ($null -eq $node) { return }
        try { $runtime = (@($node.GetCachedPropertyValue([Windows.Automation.AutomationElement]::RuntimeIdProperty)) -join '.') }
        catch { try { $runtime = (@($node.GetRuntimeId()) -join '.') } catch { $runtime = $path } }
        if ([string]::IsNullOrWhiteSpace($runtime)) { $runtime = $path }
        if (-not $seen.Add($runtime)) { return }
        try { $role = $node.Cached.ControlType.ProgrammaticName } catch { $role = Get-ElementControlTypeName $node }
        if ([string]::IsNullOrWhiteSpace($role)) { $role = Get-ElementControlTypeName $node }
        $collection = $inCollection -or $role -in @('ControlType.List', 'ControlType.DataGrid', 'ControlType.Tree', 'ControlType.Table')
        $hidden = $false
        try {
            $info = $node.Cached
            if ($null -eq $info) { $info = $node.Current }
            $hidden = [bool]$info.IsOffscreen
        } catch { try { $hidden = [bool]$node.Current.IsOffscreen } catch { } }
        $control = $role -in @('ControlType.Button', 'ControlType.CheckBox', 'ControlType.RadioButton', 'ControlType.Edit', 'ControlType.ComboBox', 'ControlType.Slider', 'ControlType.Spinner', 'ControlType.Hyperlink')
        $rank = if ($hidden) { 4 } elseif ($collection) { if ($control) { 2 } else { 3 } } elseif ($control) { 0 } else { 1 }
        $queues[$rank].Add([pscustomobject]@{ node = $node; depth = $depth; path = $path; collection = $collection })
    }
    Enqueue $root 0 '' $false
    while ($selected.Count -lt $MaxNodes) {
        $rank = -1
        for ($i = 0; $i -lt 5; $i++) { if ($offsets[$i] -lt $queues[$i].Count) { $rank = $i; break } }
        if ($rank -lt 0) { break }
        $work = $queues[$rank][$offsets[$rank]]; $offsets[$rank]++
        $selected.Add($work)
        try {
            $remaining = if ($work.depth -ge $MaxDepth) { 0 } else { [math]::Max(0, $state.limit - $state.scanned) }
            $result = Get-TreeChildren $work.node $remaining
            if ($result.truncated) { $state.truncated = $true }
            for ($i = 0; $i -lt $result.children.Count; $i++) {
                Enqueue $result.children[$i] ($work.depth + 1) ($work.path + '/' + $i.ToString('D10')) $work.collection
            }
        } catch { $state.truncated = $true }
    }
    for ($i = 0; $i -lt 5; $i++) { if ($offsets[$i] -lt $queues[$i].Count) { $state.truncated = $true } }
    [pscustomobject]@{ nodes = @($selected | Sort-Object path); truncated = $state.truncated }
}

function Render-Tree($element, $windowBounds, $TextLimit = $script:DefaultTextLimit, [int]$MaxTreeNodes = $script:AccessibilityTreeMaxNodeCount, [int]$MaxTreeDepth = $script:AccessibilityTreeMaxDepth, [int]$StartIndex = 0) {
    $records = New-Object System.Collections.Generic.List[object]
    $lines = New-Object System.Collections.Generic.List[string]
    $paths = New-Object System.Collections.Generic.List[string]
    $effectiveMaxTreeNodes = if ($MaxTreeNodes -gt 0) { $MaxTreeNodes } else { $script:AccessibilityTreeMaxNodeCount }
    $effectiveMaxTreeDepth = if ($MaxTreeDepth -gt 0) { $MaxTreeDepth } else { $script:AccessibilityTreeMaxDepth }
    $cache = New-TreeCacheRequest
    $scope = $cache.Activate()
    try {
        try { $element = $element.GetUpdatedCache($cache) } catch { }
        $plan = Get-PrioritizedTree $element $effectiveMaxTreeNodes $effectiveMaxTreeDepth
    } finally { $scope.Dispose() }
    foreach ($work in $plan.nodes) {
        $depth = $work.depth
        $index = $StartIndex + $records.Count
        $record = Get-TreeRecord $work.node $index $windowBounds $TextLimit
        $records.Add($record)
        $paths.Add([string]$work.path)
        $role = $record.localizedControlType
        if ([string]::IsNullOrWhiteSpace($role)) {
            $role = $record.controlType
        }
        $title = Get-ElementTitle $record
        $actionsSegment = ""
        if ($record.actions.Count -gt 0) {
            $actionsSegment = " Secondary Actions: " + ($record.actions -join ", ")
        }
        $valueSegment = ""
        if (-not [string]::IsNullOrWhiteSpace($record.value) -and $record.value -ne $title) {
            $safeValue = (($record.value -replace "`r", "\\r") -replace "`n", "\\n")
            $valueSegment = " Value: $safeValue"
        }
        $frameSegment = ""
        if ($null -ne $record.frame) {
            $frameSegment = " Frame: {{x: {0}, y: {1}, width: {2}, height: {3}}}" -f [int][math]::Round($record.frame.x), [int][math]::Round($record.frame.y), [int][math]::Round($record.frame.width), [int][math]::Round($record.frame.height)
        }
        $lines.Add(("`t" * ($depth + 1)) + "$index $role $title$valueSegment$actionsSegment$frameSegment")

    }
    if ($plan.truncated) {
        $lines.Add('[Accessibility tree truncated: prioritized visible controls; some nodes were omitted.]')
    }

    [pscustomobject]@{
        records = $records.ToArray()
        lines = $lines.ToArray()
        paths = $paths.ToArray()
        truncated = [bool]$plan.truncated
    }
}

function Capture-WindowPngBase64($bounds, [IntPtr]$hwnd, $popups = @()) {
    if (-not (Test-CapturableFrame $bounds)) {
        return $null
    }
    $bitmap = $null
    $graphics = $null
    $stream = $null
    try {
        $bitmap = New-Object System.Drawing.Bitmap ([int][math]::Round($bounds.width)), ([int][math]::Round($bounds.height))
        $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
        Assert-CurrentWindowBounds $hwnd $bounds
        # PW_RENDERFULLCONTENT captures the requested HWND even when occluded.
        # Never substitute desktop pixels on failure: they may belong to another app.
        # The bridge process has a 30-second timeout for unresponsive renderers.
        $hdc = $graphics.GetHdc()
        try {
            if (-not [OCUWin32]::PrintWindow($hwnd, $hdc, 2)) { return $null }
        } finally { $graphics.ReleaseHdc($hdc) }
        Assert-CurrentWindowBounds $hwnd $bounds
        # Draw open popups (menus, dropdowns) where they sit over the window, bottom of the z-order first. Each is
        # captured from its own HWND, so pixels from unrelated windows are still never included.
        $popupList = @($popups)
        for ($i = $popupList.Count - 1; $i -ge 0; $i--) {
            $popupHwnd = [IntPtr]$popupList[$i].MainWindowHandle
            $popupFrame = Get-VisiblePopupFrame $popupHwnd
            if ($null -eq $popupFrame) { continue }
            $popupBitmap = New-Object System.Drawing.Bitmap ([int][math]::Round($popupFrame.width)), ([int][math]::Round($popupFrame.height))
            try {
                $popupGraphics = [System.Drawing.Graphics]::FromImage($popupBitmap)
                $popupHdc = $popupGraphics.GetHdc()
                $captured = $false
                try { $captured = [OCUWin32]::PrintWindow($popupHwnd, $popupHdc, 2) } finally { $popupGraphics.ReleaseHdc($popupHdc); $popupGraphics.Dispose() }
                if ($captured) { $graphics.DrawImage($popupBitmap, [float]($popupFrame.x - $bounds.x), [float]($popupFrame.y - $bounds.y)) }
            } finally { $popupBitmap.Dispose() }
        }
        $stream = New-Object System.IO.MemoryStream
        $bitmap.Save($stream, [System.Drawing.Imaging.ImageFormat]::Png)
        $bytes = $stream.ToArray()
        return [Convert]::ToBase64String($bytes)
    } catch {
        return $null
    } finally {
        if ($null -ne $graphics) { $graphics.Dispose() }
        if ($null -ne $bitmap) { $bitmap.Dispose() }
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

function Test-FocusInWindow($focused, $root) {
    if ($null -eq $root) { return $true }
    for ($depth = 0; $null -ne $focused -and $depth -lt 64; $depth++) {
        if ($root.Equals($focused)) { return $true }
        $focused = [Windows.Automation.TreeWalker]::RawViewWalker.GetParent($focused)
    }
    return $false
}

function Get-FocusedSummary($processId, $TextLimit = $script:DefaultTextLimit, $root = $null) {
    try {
        $focused = [Windows.Automation.AutomationElement]::FocusedElement
        if ($null -ne $focused -and $focused.Current.ProcessId -eq $processId -and (Test-FocusInWindow $focused $root)) {
            $role = $focused.Current.LocalizedControlType
            $name = Limit-Text $focused.Current.Name $TextLimit
            if ([string]::IsNullOrWhiteSpace($name)) {
                return $role
            }
            return "$role $name"
        }
    } catch {
    }
    return $null
}

# Three states: false is a known non-Chromium window; null means classification
# failed. Unknown windows omit optional selected text instead of probing a risky provider.
function Test-ChromiumWindow($processId) {
    try {
        $process = Get-Process -Id $processId -ErrorAction Stop
        $className = [OCUWin32]::WindowClass($process.MainWindowHandle, [uint32]$processId)
        if ([string]::IsNullOrEmpty($className)) { return $null }
        return $className -like "Chrome_*"
    } catch { return $null }
}

function Read-SafeSelectedText($focused, $TextLimit) {
    if (Test-PasswordElement $focused) { return $null }
    # Embedded Chromium controls can live under a non-Chromium host HWND.
    if ($focused.Current.FrameworkId -eq 'Chrome' -or $focused.Current.ClassName -like 'Chrome_*') { return $null }
    $textPattern = $focused.GetCurrentPattern([Windows.Automation.TextPattern]::Pattern)
    $selection = $textPattern.GetSelection()
    if ($selection.Count -gt 0) {
        $maxLength = if ($null -eq $TextLimit) { -1 } else { [int]$TextLimit + 1 }
        return Limit-Text ($selection.Item(0).GetText($maxLength)) $TextLimit
    }
    return $null
}

function Get-SelectedText($processId, $TextLimit = $script:DefaultTextLimit, $root = $null) {
    # Chromium and Electron UIA providers raise an uncatchable AccessViolationException
    # inside TextPatternRange.GetText, which terminates the PowerShell runspace and
    # fails every observation/action for that app. Skip the selection read for them.
    if ((Test-ChromiumWindow $processId) -ne $false) {
        return $null
    }
    try {
        $focused = [Windows.Automation.AutomationElement]::FocusedElement
        if ($null -eq $focused -or $focused.Current.ProcessId -ne $processId -or -not (Test-FocusInWindow $focused $root)) {
            return $null
        }
        return Read-SafeSelectedText $focused $TextLimit
    } catch {
    }
    return $null
}

function Resolve-ObservationOptions($operation) {
    $values = @{ include_ax = $true; include_screenshot = $true }
    foreach ($key in @("include_ax", "include_screenshot")) {
        $property = $operation.PSObject.Properties[$key]
        if ($null -ne $property) {
            if ($property.Value -isnot [bool]) { throw "$key must be a boolean" }
            $values[$key] = $property.Value
        }
    }
    if (-not $values.include_ax -and -not $values.include_screenshot) {
        throw "At least one of include_ax or include_screenshot must be true"
    }
    return [pscustomobject]$values
}

function Build-Snapshot([string]$query, $TextLimit = $script:DefaultTextLimit, [int]$MaxTreeNodes = $script:AccessibilityTreeMaxNodeCount, [int]$MaxTreeDepth = $script:AccessibilityTreeMaxDepth, [bool]$IncludeAX = $true, [bool]$IncludeScreenshot = $true, [long]$WindowId = 0, [switch]$FallBackToApp) {
    if (-not $IncludeAX -and -not $IncludeScreenshot) {
        throw "At least one of include_ax or include_screenshot must be true"
    }
    $process = $null
    if ($WindowId -gt 0) {
        try { $process = Resolve-WindowById $query $WindowId }
        catch { if (-not $FallBackToApp -or $_.Exception.Message -notmatch '^windowNotFound') { throw } }
    }
    $windowBound = $null -ne $process
    if (-not $windowBound) { $process = Resolve-App $query }
    $element = Get-MainElement $process
    $bounds = Get-WindowBounds $process $element
    $rendered = @{ lines = @(); records = @() }
    $focus = $null
    $selection = $null
    $image = $null
    $popups = @(Get-PopupWindows $process)
    if ($IncludeAX) {
        $nodeBudget = if ($MaxTreeNodes -gt 0) { $MaxTreeNodes } else { $script:AccessibilityTreeMaxNodeCount }
        # Popups are small and are what the user just opened, so they keep a share of the node budget.
        $popupReserve = if ($popups.Count -gt 0) { [int][math]::Min(300, [math]::Floor($nodeBudget / 4)) } else { 0 }
        $rendered = Render-Tree $element $bounds $TextLimit ([math]::Max(1, $nodeBudget - $popupReserve)) $MaxTreeDepth
        $records = New-Object System.Collections.Generic.List[object]
        $lines = New-Object System.Collections.Generic.List[string]
        foreach ($record in $rendered.records) { $records.Add($record) }
        foreach ($line in $rendered.lines) { $lines.Add($line) }
        $mainPaths = @($rendered.paths)
        foreach ($popup in $popups) {
            # UI Automation already lists owned popups (WPF menus, for example) under their owner. Tag that subtree
            # with the popup's HWND so actions reach it, instead of rendering it twice.
            $rootIndex = -1
            for ($i = 0; $i -lt $rendered.records.Count; $i++) {
                if ([long]$rendered.records[$i].nativeWindowHandle -eq [long]$popup.MainWindowHandle) { $rootIndex = $i; break }
            }
            if ($rootIndex -ge 0) {
                $rootPath = $mainPaths[$rootIndex]
                for ($i = 0; $i -lt $rendered.records.Count; $i++) {
                    if ($i -eq $rootIndex -or $mainPaths[$i].StartsWith($rootPath + '/')) {
                        $rendered.records[$i] | Add-Member -NotePropertyName windowHandle -NotePropertyValue ([long]$popup.MainWindowHandle) -Force
                    }
                }
                continue
            }
            $remaining = $nodeBudget - $records.Count
            if ($remaining -le 0) { $lines.Add('[Popup windows omitted: the node budget is spent.]'); break }
            $popupHwnd = [IntPtr]$popup.MainWindowHandle
            $popupFrame = Get-VisiblePopupFrame $popupHwnd
            if ($null -eq $popupFrame) { continue }
            $label = if ([string]::IsNullOrWhiteSpace($popup.MainWindowTitle)) { $popup.WindowClass } else { Limit-Text $popup.MainWindowTitle $TextLimit }
            $lines.Add(("Popup window {0} ({1}) Frame: {{x: {2}, y: {3}, width: {4}, height: {5}}}" -f [long]$popupHwnd, $label,
                [int][math]::Round($popupFrame.x - $bounds.x), [int][math]::Round($popupFrame.y - $bounds.y), [int][math]::Round($popupFrame.width), [int][math]::Round($popupFrame.height)))
            try {
                Assert-WindowResponds $popupHwnd $process.ProcessName
                $popupTree = Render-Tree ([Windows.Automation.AutomationElement]::FromHandle($popupHwnd)) $bounds $TextLimit $remaining $MaxTreeDepth $records.Count
                foreach ($record in $popupTree.records) {
                    $record | Add-Member -NotePropertyName windowHandle -NotePropertyValue ([long]$popupHwnd) -Force
                    $records.Add($record)
                }
                foreach ($line in $popupTree.lines) { $lines.Add($line) }
            } catch {
                $lines.Add("[Popup window $([long]$popupHwnd) could not be read: $($_.Exception.Message)]")
            }
        }
        $rendered = @{ lines = $lines.ToArray(); records = $records.ToArray() }
        $focusRoot = if ($windowBound) { $element } else { $null }
        $focus = Get-FocusedSummary $process.Id $TextLimit $focusRoot
        $selection = Get-SelectedText $process.Id $TextLimit $focusRoot
    }
    if ($IncludeScreenshot) { $image = Capture-WindowPngBase64 $bounds ([IntPtr]$process.MainWindowHandle) $popups }
    [pscustomobject]@{
        app = [pscustomobject]@{
            name = $process.ProcessName
            bundleIdentifier = $process.ProcessName
            pid = [int]$process.Id
        }
        windowHandle = [long]$process.MainWindowHandle
        windowBound = $windowBound
        windowTitle = Limit-Text $process.MainWindowTitle $TextLimit
        windowBounds = $bounds
        screenshotPngBase64 = $image
        treeLines = @($rendered.lines)
        focusedSummary = $focus
        selectedText = $selection
        elements = @($rendered.records)
    }
}

function List-Apps {
    $lines = New-Object System.Collections.Generic.List[string]
    $windows = @(Get-AppWindows)
    # Each app with the window Resolve-App picks for it: its topmost capturable window, taskbars aside.
    $apps = @($windows | Where-Object { -not (Test-TaskbarClass $_.WindowClass) } | Group-Object Id | ForEach-Object { Select-UsableWindow @($_.Group) })
    foreach ($process in ($apps | Sort-Object ProcessName, Id)) {
        if ($null -eq (Get-CapturableWindowFrame ([IntPtr]$process.MainWindowHandle))) {
            continue
        }
        $title = $process.MainWindowTitle
        if ([string]::IsNullOrWhiteSpace($title)) {
            $title = "untitled"
        }
        $lines.Add(("{0} -- {1} [running, pid={2}, window={3}]" -f $process.ProcessName, $process.ProcessName, $process.Id, $title))
    }
    foreach ($taskbar in @(Get-TaskbarWindows $windows)) {
        $frame = Get-CapturableWindowFrame ([IntPtr]$taskbar.MainWindowHandle)
        if ($null -eq $frame) { continue }
        $lines.Add(("{0} -- {1} [running, pid={2}, window={0} at {3},{4} {5}x{6}]" -f $taskbar.TaskbarName, $taskbar.ProcessName, $taskbar.Id, $frame.x, $frame.y, $frame.width, $frame.height))
    }
    return ($lines -join "`n")
}

function Same-RuntimeId($left, $right) {
    if ($null -eq $left -or $null -eq $right -or $left.Count -ne $right.Count) {
        return $false
    }
    for ($i = 0; $i -lt $left.Count; $i++) {
        if ([int]$left[$i] -ne [int]$right[$i]) {
            return $false
        }
    }
    return $true
}

function Get-AllElements($root) {
    $items = New-Object System.Collections.Generic.List[object]
    $items.Add($root)
    try {
        $descendants = $root.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition)
        for ($i = 0; $i -lt $descendants.Count; $i++) {
            $items.Add($descendants.Item($i))
        }
    } catch {
    }
    return $items.ToArray()
}

function Test-RealtimePopupHandle($process, [long]$handle) {
    if ($handle -le 0 -or $handle -eq [long]$process.MainWindowHandle) { return $false }
    return [bool](@(Get-PopupWindows $process | Where-Object { [long]$_.MainWindowHandle -eq $handle }).Count -gt 0)
}

function Find-Element($process, $record) {
    if ($null -eq $record) { return $null }
    $root = $null
    if ($null -eq $record.PSObject.Properties['nativeWindowHandle']) {
        # Realtime elements may carry a child HWND in windowHandle; only an
        # actual top-level popup window should be used as the search root.
        if ($null -ne $record.windowHandle -and (Test-RealtimePopupHandle $process ([long]$record.windowHandle))) {
            $root = [Windows.Automation.AutomationElement]::FromHandle([IntPtr][long]$record.windowHandle)
        } else {
            $root = Get-MainElement $process
        }
    } elseif ($null -ne $record.windowHandle -and [long]$record.windowHandle -gt 0 -and [long]$record.windowHandle -ne [long]$process.MainWindowHandle) {
        $popup = @(Get-PopupWindows $process | Where-Object { [long]$_.MainWindowHandle -eq [long]$record.windowHandle })
        if ($popup.Count -eq 0) { throw "The popup window holding element $($record.index) closed. Run get_app_state again before acting; nothing was sent." }
        $root = [Windows.Automation.AutomationElement]::FromHandle([IntPtr][long]$record.windowHandle)
    } else {
        $root = Get-MainElement $process
    }
    foreach ($element in (Get-AllElements $root)) {
        try {
            if (-not (Same-RuntimeId @($element.GetRuntimeId()) @($record.runtimeId))) { continue }
            $current = $element.Current
            if ($current.ControlType.ProgrammaticName -ceq $record.controlType -and
                ([string]$current.AutomationId) -ceq ([string]$record.automationId) -and
                -not [string]::IsNullOrEmpty($record.nameDigest) -and
                (Get-NameDigest $current.Name) -ceq $record.nameDigest) {
                return $element
            }
        } catch { }
    }
    throw "Element $($record.index) changed or is no longer available. Run get_app_state again before acting; nothing was sent."
}

function Invoke-VerifiedSetValue($pattern, [string]$value) {
    if ($pattern.Current.IsReadOnly) { throw "Cannot set a value for an element that is not settable" }
    $pattern.SetValue($value)
    $clock = [Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $matched = $false
        try { $matched = [string]::Equals($pattern.Current.Value, $value, [StringComparison]::Ordinal) } catch { }
        if ($matched) { return }
        if ($clock.Elapsed.TotalSeconds -ge 0.6) {
            throw "set_value could not verify the requested value. Read the current value before retrying; the write may have changed the control."
        }
        Start-Sleep -Milliseconds 50
    }
}

# Toggle, Select, Expand and Collapse return nothing, and a control can ignore them (the app vetoes the change, or
# holds the state in a binding it does not let go of). As with set_value, the state is read back for up to 0.6 s
# and never sent twice; an unverified action may still apply, so the caller is told to observe before retrying.
function Wait-PatternState([scriptblock]$reached) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $held = $false
        try { $held = [bool](& $reached) } catch { }
        if ($held) { return $true }
        if ($clock.Elapsed.TotalSeconds -ge 0.6) { return $false }
        Start-Sleep -Milliseconds 50
    }
}

function Invoke-VerifiedToggle($pattern) {
    $before = [string]$pattern.Current.ToggleState
    $pattern.Toggle()
    if (-not (Wait-PatternState { [string]$pattern.Current.ToggleState -ne $before })) {
        throw "Toggle could not be verified: the control still reads $before. Read its state before retrying; the toggle may still apply."
    }
}

function Invoke-VerifiedSelect($pattern) {
    $pattern.Select()
    if (-not (Wait-PatternState { $pattern.Current.IsSelected })) {
        throw "Select could not be verified: the item is still not selected. Read its state before retrying; the selection may still apply."
    }
}

function Invoke-VerifiedDisclosure($pattern, [bool]$expand) {
    if ($expand) { $pattern.Expand() } else { $pattern.Collapse() }
    if (-not (Wait-PatternState {
        $state = [string]$pattern.Current.ExpandCollapseState
        if ($expand) { $state -eq "Expanded" -or $state -eq "PartiallyExpanded" } else { $state -eq "Collapsed" }
    })) {
        $action = if ($expand) { "Expand" } else { "Collapse" }
        throw "$action could not be verified: the item still reads $($pattern.Current.ExpandCollapseState). Read its state before retrying; the change may still apply."
    }
}

function Get-CurrentPatternOrNull($element, $pattern) {
    try {
        return $element.GetCurrentPattern($pattern)
    } catch {
        return $null
    }
}

function Invoke-PreferredClick($element) {
    $invoke = Get-CurrentPatternOrNull $element ([Windows.Automation.InvokePattern]::Pattern)
    if ($null -ne $invoke) {
        $invoke.Invoke()
        return $true
    }
    $selection = Get-CurrentPatternOrNull $element ([Windows.Automation.SelectionItemPattern]::Pattern)
    if ($null -ne $selection) {
        Invoke-VerifiedSelect $selection
        return $true
    }
    $toggle = Get-CurrentPatternOrNull $element ([Windows.Automation.TogglePattern]::Pattern)
    if ($null -ne $toggle) {
        Invoke-VerifiedToggle $toggle
        return $true
    }
    return $false
}

function Invoke-SecondaryAction($element, [string]$action) {
    switch ($action.ToLowerInvariant()) {
        "invoke" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.InvokePattern]::Pattern)
            if ($null -ne $pattern) { $pattern.Invoke(); return }
        }
        "toggle" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.TogglePattern]::Pattern)
            if ($null -ne $pattern) { Invoke-VerifiedToggle $pattern; return }
        }
        "select" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.SelectionItemPattern]::Pattern)
            if ($null -ne $pattern) { Invoke-VerifiedSelect $pattern; return }
        }
        "expand" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ExpandCollapsePattern]::Pattern)
            if ($null -ne $pattern) { Invoke-VerifiedDisclosure $pattern $true; return }
        }
        "collapse" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ExpandCollapsePattern]::Pattern)
            if ($null -ne $pattern) { Invoke-VerifiedDisclosure $pattern $false; return }
        }
        "scrollintoview" {
            $pattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ScrollItemPattern]::Pattern)
            if ($null -ne $pattern) { $pattern.ScrollIntoView(); return }
        }
        "setfocus" {
            if (-not (Test-EnvFlagEnabled "OPEN_COMPUTER_USE_WINDOWS_ALLOW_FOCUS_ACTIONS")) {
                throw "SetFocus is disabled by default to avoid stealing user focus; set OPEN_COMPUTER_USE_WINDOWS_ALLOW_FOCUS_ACTIONS=1 to enable it."
            }
            $element.SetFocus()
            return
        }
    }
    throw "$action is not a valid secondary action for $($operation.element.index)"
}

function Invoke-Scroll($element, [string]$direction, [double]$pages) {
    $scroll = Get-CurrentPatternOrNull $element ([Windows.Automation.ScrollPattern]::Pattern)
    if ($null -eq $scroll) {
        return $false
    }
    $horizontal = [Windows.Automation.ScrollAmount]::NoAmount
    $vertical = [Windows.Automation.ScrollAmount]::NoAmount
    if ($direction -eq "up") { $vertical = [Windows.Automation.ScrollAmount]::LargeDecrement }
    elseif ($direction -eq "down") { $vertical = [Windows.Automation.ScrollAmount]::LargeIncrement }
    elseif ($direction -eq "left") { $horizontal = [Windows.Automation.ScrollAmount]::LargeDecrement }
    elseif ($direction -eq "right") { $horizontal = [Windows.Automation.ScrollAmount]::LargeIncrement }
    $repeat = [math]::Max(1, [int][math]::Ceiling($pages))
    for ($i = 0; $i -lt $repeat; $i++) {
        try {
            $scroll.Scroll($horizontal, $vertical)
        } catch {
            # A provider may act before throwing, even on the first page. Never
            # replay an attempted pattern action through a second input method.
            throw "ScrollPattern failed after $i completed page calls; scrolling may already have occurred. Run get_app_state before retrying. No wheel fallback was sent."
        }
        Start-Sleep -Milliseconds 40
    }
    return $true
}

function Find-TextEntryElement($process) {
    $focused = $null
    try { $focused = [Windows.Automation.AutomationElement]::FocusedElement } catch { }
    if ($null -ne $focused -and $focused.Current.ProcessId -eq $process.Id) {
        $focusedValue = Get-CurrentPatternOrNull $focused ([Windows.Automation.ValuePattern]::Pattern)
        if ($null -ne $focusedValue) {
            if ($focusedValue.Current.IsReadOnly) { throw "The focused text field is read-only." }
            return $focused
        }
        throw "The focused control is not a writable text field; refusing to choose another field."
    }

    # Count all textual controls, including read-only fields and Document controls
    # without ValuePattern. Filtering by writability first can hide the real target.
    $all = @(Get-AllElements (Get-MainElement $process))
    $textFields = @($all | Where-Object { (Get-ElementControlTypeName $_) -match "Edit|Document" })
    if ($textFields.Count -gt 1) {
        throw "$($process.ProcessName) has $($textFields.Count) text fields and none has keyboard focus, so type_text cannot tell which one to type into. Click the field first, or use set_value."
    }
    if ($textFields.Count -eq 1) {
        $valuePattern = Get-CurrentPatternOrNull $textFields[0] ([Windows.Automation.ValuePattern]::Pattern)
        if ($null -eq $valuePattern -or $valuePattern.Current.IsReadOnly) {
            throw "The only text field is read-only or has no writable ValuePattern."
        }
        return $textFields[0]
    }
    return $null
}

function Get-NativeWindowHandle($element) {
    $handle = Get-ElementInt64 $element "NativeWindowHandle"
    if ($handle -le 0) {
        return [IntPtr]::Zero
    }
    return [IntPtr]$handle
}

function Test-TextWindowHandleCandidate($process, $element) {
    if ($null -eq $element) {
        return $false
    }
    $handle = Get-NativeWindowHandle $element
    if ($handle -eq [IntPtr]::Zero -or $handle -eq [IntPtr]$process.MainWindowHandle) {
        return $false
    }
    $controlType = Get-ElementControlTypeName $element
    $className = Get-ElementString $element "ClassName"
    return (
        $controlType -like "*Edit*" -or
        $controlType -like "*Document*" -or
        $className -like "*Edit*" -or
        $className -like "*Rich*" -or
        $className -like "*Text*"
    )
}

function Find-TextEntryWindowHandle($process, $preferredElement) {
    # Do not replace a selected UIA target with some other child HWND.
    if (Test-TextWindowHandleCandidate $process $preferredElement) {
        return Get-NativeWindowHandle $preferredElement
    }
    return [IntPtr]::Zero
}

function Invoke-TypeText($process, [string]$text) {
    # The edit control with keyboard focus is the one typing would reach. UI Automation's focused element only
    # names it while the app is in the foreground; the window's own thread can name it otherwise.
    $hwnd = [IntPtr]$process.MainWindowHandle
    $focus = $hwnd
    if (-not $process.Hosted) { $focus = Get-PostedKeyTarget $hwnd }
    if ($focus -ne $hwnd -and (Test-EditWindowClass ([OCUWin32]::ClassName($focus)))) {
        if (([OCUWin32]::GetWindowLong($focus, $GWL_STYLE) -band $ES_READONLY) -ne 0) {
            throw "The focused text field is read-only."
        }
        return (Send-TextToEditHandle $focus $text $null)
    }
    if ($focus -ne $hwnd) {
        throw "The focused control is not a supported text field; refusing to choose another field."
    }
    $element = Find-TextEntryElement $process
    $targetHwnd = Find-TextEntryWindowHandle $process $element
    if ($targetHwnd -ne [IntPtr]::Zero -and (Send-TextToEditHandle $targetHwnd $text $element)) {
        return $true
    }

    if ($null -ne $element) {
        $valuePattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ValuePattern]::Pattern)
        if ($null -ne $valuePattern -and -not $valuePattern.Current.IsReadOnly) {
            if (-not (Test-EnvFlagEnabled "OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK")) {
                throw "UIA ValuePattern text fallback is disabled by default because it may bring the target app to the foreground; set OPEN_COMPUTER_USE_WINDOWS_ALLOW_UIA_TEXT_FALLBACK=1 to enable it."
            }
            $current = ""
            try { $current = [string]$valuePattern.Current.Value } catch {}
            $valuePattern.SetValue($current + $text)
            return $true
        }
    }
    return $false
}

# --- Desktop observation and mouse opening (M-7 additive v0.2) --------------
# These helpers back realtime_desktop_observe / realtime_desktop_preflight /
# realtime_desktop_action. They are separate from posted window messages and
# never enable the generic method:"global" action path. Desktop mouse input is
# validated SendInput click/hover/drag/move on observed desktop points.

$script:DesktopDefaultWaitForWindowMs = 5000
$script:DesktopMaxWaitForWindowMs = 15000
$script:DesktopPollIntervalMs = 150
$script:DesktopMaxMoveDurationMs = 5000
$script:DesktopDefaultHoverMs = 300
$script:DesktopDefaultDragMs = 400
$script:DesktopMinPointerSpeedPxPerSec = 50
$script:DesktopMaxPointerSpeedPxPerSec = 20000
$script:DesktopDefaultMoveSpeedPxPerSec = 1200
$script:DesktopMaxWindows = 40
$script:DesktopMaxElements = 256
$script:DesktopMaxIconElements = 160

function Throw-DesktopDomainError([string]$code, [string]$message) {
    $exception = New-Object System.Exception $message
    $exception.Data["ocuCode"] = $code
    throw $exception
}

function Get-DesktopErrorCode($errorRecord, [string]$fallback = "action/preflight_failed") {
    try {
        if ($null -ne $errorRecord -and $null -ne $errorRecord.Exception -and $null -ne $errorRecord.Exception.Data) {
            if ($errorRecord.Exception.Data.Contains("ocuCode")) {
                $code = [string]$errorRecord.Exception.Data["ocuCode"]
                if (-not [string]::IsNullOrWhiteSpace($code)) { return $code }
            }
        }
    } catch { }
    return $fallback
}

function Test-DesktopMouseDisabled {
    $value = [Environment]::GetEnvironmentVariable("OPEN_COMPUTER_USE_DESKTOP_MOUSE")
    if ([string]::IsNullOrWhiteSpace($value)) { return $false }
    $normalized = $value.Trim().ToLowerInvariant()
    return @("0", "false", "no", "off", "disabled") -contains $normalized
}

function Assert-DesktopMouseAvailable([switch]$DisableSafetyGuards) {
    if ($DisableSafetyGuards) { return }
    if (Test-DesktopMouseDisabled) {
        Throw-DesktopDomainError "safety/desktop_mouse_disabled" "Desktop mouse capability is disabled by OPEN_COMPUTER_USE_DESKTOP_MOUSE."
    }
    if (-not [OCUWin32]::IsDefaultInputDesktop()) {
        Throw-DesktopDomainError "safety/secure_desktop" "The active input desktop is not the default interactive desktop (secure desktop/UAC, lock screen or non-interactive session)."
    }
}

function ConvertTo-DesktopSafeText([string]$text, [int]$limit) {
    if ($null -eq $text) { return "" }
    $clean = ($text -replace "[\x00-\x1f\x7f]", " ").Trim()
    if ($limit -gt 0 -and $clean.Length -gt $limit) {
        return $clean.Substring(0, $limit)
    }
    return $clean
}

function ConvertTo-LongRectMap($frame) {
    if ($null -eq $frame) { return $null }
    return [ordered]@{
        x = [long][math]::Round([double]$frame.x)
        y = [long][math]::Round([double]$frame.y)
        width = [long][math]::Round([double]$frame.width)
        height = [long][math]::Round([double]$frame.height)
    }
}

function Get-ProcessNameById([int]$processId) {
    if ($processId -le 0) { return "" }
    try {
        $process = Get-Process -Id $processId -ErrorAction Stop
        return [string]$process.ProcessName
    } catch {
        return ""
    }
}

function Test-DesktopWindowCloaked([IntPtr]$hwnd) {
    try {
        [int]$cloaked = 0
        $result = [OCUWin32]::DwmGetWindowAttribute($hwnd, 14, [ref]$cloaked, 4)
        if ($result -ne 0 -or $cloaked -ne 0) { return $true }
    } catch {
        return $true
    }
    return $false
}

function Get-DesktopWindowShellRole([string]$className, [string]$processName) {
    if ($className -in @("Shell_TrayWnd", "Shell_SecondaryTrayWnd")) { return "taskbar" }
    if ($className -in @("Progman", "WorkerW")) { return "desktop" }
    $pn = ([string]$processName).ToLowerInvariant()
    if ($pn -in @("startmenuexperiencehost", "searchhost", "searchapp", "searchui")) { return "startMenu" }
    if ($pn -eq "shellexperiencehost") { return "shell" }
    return "window"
}

function Get-DesktopForegroundRootId {
    $foreground = [OCUWin32]::GetForegroundWindow()
    if ($foreground -eq [IntPtr]::Zero) { return [long]0 }
    $root = [OCUWin32]::GetAncestor($foreground, 2)
    if ($root -eq [IntPtr]::Zero) { $root = $foreground }
    return [long]$root
}

function Get-DesktopWindowEntry($topWindow, [hashtable]$processNames, [long]$foregroundId, [int]$ownPid, [int]$runtimePid) {
    $pidValue = [int]$topWindow.ProcessId
    if ($pidValue -le 0 -or $pidValue -eq $ownPid -or ($runtimePid -gt 0 -and $pidValue -eq $runtimePid)) { return $null }
    $processName = ""
    if ($processNames.ContainsKey($pidValue)) { $processName = [string]$processNames[$pidValue] }
    else {
        $processName = Get-ProcessNameById $pidValue
        $processNames[$pidValue] = $processName
    }
    if ([string]::IsNullOrWhiteSpace($processName)) { return $null }
    $frame = Get-WindowRectFrame $topWindow.Handle
    if ($null -eq $frame -or $frame.width -le 0 -or $frame.height -le 0) { return $null }
    $className = [string]$topWindow.ClassName
    $role = Get-DesktopWindowShellRole $className $processName
    return [ordered]@{
        windowId = [long]$topWindow.Handle
        pid = $pidValue
        processName = $processName
        windowTitle = ConvertTo-DesktopSafeText ([string]$topWindow.Title) 200
        windowClass = $className
        bounds = ConvertTo-LongRectMap $frame
        enabled = [bool]$topWindow.Enabled
        hosted = [bool]$topWindow.Hosted
        minimized = [bool][OCUWin32]::IsIconic($topWindow.Handle)
        foreground = ([long]$topWindow.Handle -eq $foregroundId)
        hasTaskbar = ($role -eq "taskbar")
        shellRole = $role
    }
}

function Get-DesktopShellRootPriority([string]$role, [string]$className) {
    if ($role -eq "startMenu" -or $role -eq "shell") { return 0 }
    if ($role -eq "desktop") { return 1 }
    if ($role -eq "taskbar" -and $className -eq "Shell_TrayWnd") { return 2 }
    if ($role -eq "taskbar") { return 3 }
    return 4
}

function Add-DesktopUniqueString([System.Collections.Generic.List[string]]$list, [string]$value) {
    if (-not [string]::IsNullOrWhiteSpace($value) -and -not $list.Contains($value)) { $list.Add($value) }
}

function Get-DesktopTopLevelWindows {
    return [OCUWin32]::TopLevelWindows()
}

function Test-DesktopStopOverlayWindow($window) {
    if ($null -eq $window -or [string]$window.ClassName -notlike 'Chrome_WidgetWin_*') { return $false }
    # Title from stop-pill.html, encoded for Windows PowerShell 5.1.
    $stopTitle = [string][char]0x505C + [char]0x6B62
    return [string]$window.Title -ceq $stopTitle
}

function Get-DesktopRootWindowAtPoint([int]$x, [int]$y) {
    $point = New-Object OCUWin32+POINT
    $point.X = $x
    $point.Y = $y
    $rawHit = [OCUWin32]::WindowFromPoint($point)
    if ($rawHit -eq [IntPtr]::Zero) { return [IntPtr]::Zero }
    $root = [OCUWin32]::GetAncestor($rawHit, 2)
    if ($root -eq [IntPtr]::Zero) { $root = $rawHit }
    return $root
}

# The virtual screen is only the bounding rectangle of all monitors. With mixed
# DPI/height layouts that rectangle includes dead gaps with no physical monitor,
# where pointer movement is clamped and hit-testing is not actionable.
function Test-DesktopPointOnMonitor([int]$x, [int]$y) {
    $point = New-Object OCUWin32+POINT
    $point.X = $x
    $point.Y = $y
    $monitor = [OCUWin32]::MonitorFromPoint($point, 0)
    return ($monitor -ne [IntPtr]::Zero)
}

function Test-DesktopWindowMinimized([IntPtr]$hwnd) {
    return [bool][OCUWin32]::IsIconic($hwnd)
}

function Test-DefaultInputDesktopAvailable {
    return [bool][OCUWin32]::IsDefaultInputDesktop()
}

function Get-ProcessIntegrityLevel([int]$processId) {
    return [int][OCUWin32]::IntegrityLevel([uint32]$processId)
}

function Get-DesktopFocusedWindow([IntPtr]$hwnd) {
    return [OCUWin32]::FocusedWindow($hwnd)
}

function Get-WindowRootHandle([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) { return [IntPtr]::Zero }
    $root = [OCUWin32]::GetAncestor($hwnd, 2)
    if ($root -eq [IntPtr]::Zero) { $root = $hwnd }
    return $root
}

function Test-VirtualKeyDown([int]$virtualKey) {
    return ([OCUWin32]::GetAsyncKeyState($virtualKey) -lt 0)
}

function Send-FocusedVirtualKeyEvent([int]$virtualKey, [bool]$up) {
    [OCUWin32]::KeyInput($virtualKey, $up)
}

function Send-FocusedUnicodeKeyEvent([int]$charCode, [bool]$up) {
    [OCUWin32]::UnicodeInput($charCode, $up)
}

function Get-DesktopAutomationRoot([IntPtr]$hwnd) {
    return [Windows.Automation.AutomationElement]::FromHandle($hwnd)
}

# A shell element is only actionable when the top-level window under its center
# point is the shell window that owns it. Elements covered by another top-level
# window (for example a maximized app hiding the taskbar) stay in the
# accessibility tree but would fail hit-testing, so observation must skip them.
function Test-DesktopShellElementVisible($frame, [long]$ownerWindowId) {
    $rect = ConvertTo-LongRectMap $frame
    if ($null -eq $rect -or $rect.width -le 0 -or $rect.height -le 0) { return $false }
    $centerX = [int]($rect.x + [long][math]::Floor([double]$rect.width / 2.0))
    $centerY = [int]($rect.y + [long][math]::Floor([double]$rect.height / 2.0))
    $hitRoot = Get-DesktopRootWindowAtPoint $centerX $centerY
    if ($hitRoot -eq [IntPtr]::Zero) { return $false }
    return ([long]$hitRoot -eq $ownerWindowId)
}

function Get-DesktopShellObservation($windows, $virtualScreen, [int]$maxElements, [int]$textLimit) {
    $elements = New-Object System.Collections.Generic.List[object]
    $limitations = New-Object System.Collections.Generic.List[string]
    $truncated = $false
    $occludedCount = 0
    $roots = New-Object System.Collections.Generic.List[object]
    $seenRoots = @{}
    $maxRoots = 8
    foreach ($entry in $windows) {
        $role = [string]$entry.shellRole
        $rootHwnd = [IntPtr]::Zero
        $desktopListView = [IntPtr]::Zero
        if ($role -eq "taskbar" -or $role -eq "startMenu" -or $role -eq "shell") {
            $rootHwnd = [IntPtr][long]$entry.windowId
        } elseif ($role -eq "desktop") {
            $listView = [OCUWin32]::FindDescendantByClass([IntPtr][long]$entry.windowId, "SysListView32", 5)
            if ($listView -ne [IntPtr]::Zero) { $rootHwnd = $listView; $desktopListView = $listView }
            else { $rootHwnd = [IntPtr][long]$entry.windowId }
        }
        if ($rootHwnd -eq [IntPtr]::Zero) { continue }
        $key = [long]$rootHwnd
        if ($seenRoots.ContainsKey($key)) { continue }
        $seenRoots[$key] = $true
        $roots.Add([pscustomobject]@{
            hwnd = $rootHwnd
            desktopListView = $desktopListView
            windowId = [long]$entry.windowId
            role = $role
            priority = (Get-DesktopShellRootPriority $role ([string]$entry.windowClass))
        })
    }
    if ($roots.Count -eq 0) {
        Add-DesktopUniqueString $limitations "shell_elements_unavailable"
    }
    $roots = @($roots | Sort-Object priority)
    $effectiveRoots = @($roots | Select-Object -First $maxRoots)
    if ($roots.Count -gt $maxRoots) { $truncated = $true }
    $perRootBudget = [math]::Min(32, [math]::Max(8, [int][math]::Floor($maxElements / [math]::Max(1, $effectiveRoots.Count))))
    $elementNameLimit = [math]::Max(32, [math]::Min(120, $textLimit))
    foreach ($root in $effectiveRoots) {
        if ($elements.Count -ge $maxElements) { $truncated = $true; break }
        $remaining = $maxElements - $elements.Count
        if ($root.role -eq "desktop") {
            # Desktop icon lists can be long; reserve a larger bounded slice
            # for the desktop root so icons are not lost behind taskbar/Start
            # shell elements while total elements stay within maxElements.
            $desktopBudget = [math]::Min($script:DesktopMaxIconElements, [math]::Max(8, ($maxElements - 64)))
            $rootNodes = [math]::Min($desktopBudget, $remaining)
        } else {
            $rootNodes = [math]::Min($perRootBudget, $remaining)
        }
        if ($root.role -eq "desktop" -and $root.desktopListView -ne [IntPtr]::Zero) {
            try {
                $icons = @([OCUWin32]::DesktopIcons([IntPtr]$root.desktopListView))
                if ($icons.Count -gt 0) {
                    $addedForRoot = 0
                    $occludedForRoot = 0
                    foreach ($icon in $icons) {
                        if ($elements.Count -ge $maxElements -or $addedForRoot -ge $rootNodes) { $truncated = $true; break }
                        if ($icon.Width -le 0 -or $icon.Height -le 0) { continue }
                        $iconFrame = New-Frame $icon.X $icon.Y $icon.Width $icon.Height
                        if (-not (Test-FrameIntersectsVirtualScreen $iconFrame)) { continue }
                        if (-not (Test-DesktopShellElementVisible $iconFrame ([long]$root.windowId))) {
                            $occludedForRoot++
                            $occludedCount++
                            continue
                        }
                        $rawLabel = [string]$icon.Label
                        $elements.Add([ordered]@{
                            index = [int]$elements.Count
                            windowId = [long]$root.windowId
                            runtimeId = @("desktop", ([string]$root.windowId), ([string]$elements.Count))
                            controlType = "ControlType.ListItem"
                            automationId = ""
                            nameDigest = (Get-NameDigest $rawLabel)
                            name = ConvertTo-DesktopSafeText $rawLabel $elementNameLimit
                            actions = @("Select")
                            frame = ConvertTo-LongRectMap $iconFrame
                        })
                        $addedForRoot++
                    }
                    if (($icons.Count - $occludedForRoot) -gt $addedForRoot) { $truncated = $true }
                    continue
                }
                Add-DesktopUniqueString $limitations "desktop_icons_unavailable"
            } catch {
                Add-DesktopUniqueString $limitations "desktop_icons_unavailable"
            }
        }
        try {
            $automationRoot = Get-DesktopAutomationRoot $root.hwnd
            $tree = Render-Tree $automationRoot $null $elementNameLimit $rootNodes 6 0
            foreach ($record in @($tree.records)) {
                if ($elements.Count -ge $maxElements) { $truncated = $true; break }
                $frame = $record.frame
                if ($null -eq $frame -or $frame.width -le 0 -or $frame.height -le 0) { continue }
                if (-not (Test-FrameIntersectsVirtualScreen $frame)) { continue }
                if (-not (Test-DesktopShellElementVisible $frame ([long]$root.windowId))) {
                    $occludedCount++
                    continue
                }
                $runtimeId = @()
                foreach ($part in @($record.runtimeId)) {
                    if ($null -ne $part) { $runtimeId += [string]$part }
                }
                $actions = @()
                foreach ($action in @($record.actions)) {
                    $name = [string]$action
                    if ($name -in @("Invoke", "Toggle", "Select", "ScrollIntoView", "Scroll", "SetValue", "Expand", "Collapse")) { $actions += $name }
                }
                $elements.Add([ordered]@{
                    index = [int]$elements.Count
                    windowId = [long]$root.windowId
                    runtimeId = $runtimeId
                    controlType = [string]$record.controlType
                    automationId = ConvertTo-DesktopSafeText ([string]$record.automationId) 120
                    nameDigest = [string]$record.nameDigest
                    name = ConvertTo-DesktopSafeText ([string]$record.name) $elementNameLimit
                    actions = $actions
                    frame = ConvertTo-LongRectMap $frame
                })
            }
            if ([bool]$tree.truncated) { $truncated = $true }
        } catch {
            $truncated = $true
            Add-DesktopUniqueString $limitations "shell_element_read_failed"
        }
    }
    if ($occludedCount -gt 0) {
        Add-DesktopUniqueString $limitations "shell_elements_occluded"
    }
    if ($truncated) {
        Add-DesktopUniqueString $limitations "shell_elements_truncated"
    }
    return [pscustomobject]@{
        elements = @($elements.ToArray())
        truncated = $truncated
        limitations = @($limitations.ToArray())
    }
}

function Get-RealtimeDesktopObservation($operation) {
    try {
        if (-not [OCUWin32]::IsDefaultInputDesktop()) {
            return [pscustomobject]@{ ok = $false; errorCode = "safety/secure_desktop"; error = "The active input desktop is not the default interactive desktop (secure desktop/UAC, lock screen or non-interactive session)." }
        }
        $virtualScreen = Get-VirtualScreenFrame
        if ($null -eq $virtualScreen) {
            return [pscustomobject]@{ ok = $false; errorCode = "action/target_not_found"; error = "Virtual screen bounds are unavailable." }
        }
        $maxElements = [int]$operation.max_elements
        if ($maxElements -le 0) { $maxElements = 120 }
        if ($maxElements -gt $script:DesktopMaxElements) { $maxElements = $script:DesktopMaxElements }
        $textLimit = [int]$operation.text_limit
        if ($textLimit -le 0) { $textLimit = $script:DefaultTextLimit }
        if ($textLimit -gt 500) { $textLimit = 500 }
        $ownPid = [int]$PID
        $runtimePid = 0
        if ($null -ne $operation.runtime_pid) { $runtimePid = [int]$operation.runtime_pid }
        $foregroundId = Get-DesktopForegroundRootId
        $topWindows = [OCUWin32]::TopLevelWindows()
        $processNames = @{}
        $windows = New-Object System.Collections.Generic.List[object]
        $truncated = $false
        $foregroundEntry = $null
        $taskbarIds = @()
        $startIds = @()
        $desktopIds = @()
        foreach ($top in $topWindows) {
            if (Test-DesktopWindowCloaked $top.Handle) { continue }
            $entry = Get-DesktopWindowEntry $top $processNames $foregroundId $ownPid $runtimePid
            if ($null -eq $entry) { continue }
            if ([long]$entry.windowId -eq $foregroundId) { $foregroundEntry = $entry }
            if ($entry.shellRole -eq "taskbar") { $taskbarIds += [long]$entry.windowId }
            elseif ($entry.shellRole -eq "desktop") { $desktopIds += [long]$entry.windowId }
            elseif ($entry.shellRole -eq "startMenu" -or $entry.shellRole -eq "shell") { $startIds += [long]$entry.windowId }
            if ($windows.Count -lt $script:DesktopMaxWindows) { $windows.Add($entry) }
            else { $truncated = $true }
        }
        if ($null -ne $foregroundEntry -and $windows.Count -gt 0 -and -not [bool]$foregroundEntry.foreground) {
            # keep the foreground entry visible in the bounded list
            $foregroundEntry = $null
        }
        if ($null -eq $foregroundEntry -and $foregroundId -ne 0) {
            foreach ($top in $topWindows) {
                if ([long]$top.Handle -ne $foregroundId) { continue }
                $foregroundEntry = Get-DesktopWindowEntry $top $processNames $foregroundId $ownPid $runtimePid
                break
            }
        }
        $shellObservation = Get-DesktopShellObservation $windows $virtualScreen $maxElements $textLimit
        $limitations = New-Object System.Collections.Generic.List[string]
        foreach ($item in @($shellObservation.limitations)) { Add-DesktopUniqueString $limitations ([string]$item) }
        if ($taskbarIds.Count -eq 0) { Add-DesktopUniqueString $limitations "taskbar_not_found" }
        if ($desktopIds.Count -eq 0) { Add-DesktopUniqueString $limitations "desktop_shell_not_found" }
        $desktop = [ordered]@{
            virtualScreen = ConvertTo-LongRectMap $virtualScreen
            foregroundWindow = $foregroundEntry
            windows = @($windows.ToArray())
            taskbar = [ordered]@{ present = ($taskbarIds.Count -gt 0); windowIds = $taskbarIds }
            startMenu = [ordered]@{ visible = ($startIds.Count -gt 0); windowIds = $startIds }
            desktop = [ordered]@{ present = ($desktopIds.Count -gt 0); windowIds = $desktopIds }
            elements = @($shellObservation.elements)
            truncated = [bool]($truncated -or [bool]$shellObservation.truncated)
            limitations = @($limitations.ToArray())
        }
        return [pscustomobject]@{ ok = $true; desktop = $desktop }
    } catch {
        $code = Get-DesktopErrorCode $_ "action/target_not_found"
        return [pscustomobject]@{ ok = $false; errorCode = $code; error = $_.Exception.Message }
    }
}

# Native input/screenshot guard: only Win32 window metadata plus the private
# focused recipient marker. No shell UIA, elements, limits or observe surfaces.
function Get-RealtimeInputGuard($operation) {
    try {
        if (-not (Test-DefaultInputDesktopAvailable)) {
            return [pscustomobject]@{ ok = $false; errorCode = "safety/secure_desktop"; error = "The active input desktop is not the default interactive desktop (secure desktop/UAC, lock screen or non-interactive session)." }
        }
        $virtualScreen = Get-VirtualScreenFrame
        if ($null -eq $virtualScreen) {
            return [pscustomobject]@{ ok = $false; errorCode = "action/target_not_found"; error = "Virtual screen bounds are unavailable." }
        }
        $ownPid = [int]$PID
        $runtimePid = 0
        if ($null -ne $operation -and $null -ne $operation.runtime_pid) { $runtimePid = [int]$operation.runtime_pid }
        $foregroundId = Get-DesktopForegroundRootId
        $topWindows = Get-DesktopTopLevelWindows
        $processNames = @{}
        $windows = New-Object System.Collections.Generic.List[object]
        $foregroundEntry = $null
        foreach ($top in $topWindows) {
            if (Test-DesktopWindowCloaked $top.Handle) { continue }
            $entry = Get-DesktopWindowEntry $top $processNames $foregroundId $ownPid $runtimePid
            if ($null -eq $entry) { continue }
            if ([long]$entry.windowId -eq $foregroundId) { $foregroundEntry = $entry }
            $windows.Add($entry)
        }
        if ($null -eq $foregroundEntry -and $foregroundId -ne 0) {
            foreach ($top in $topWindows) {
                if ([long]$top.Handle -ne $foregroundId) { continue }
                $foregroundEntry = Get-DesktopWindowEntry $top $processNames $foregroundId $ownPid $runtimePid
                break
            }
        }
        $focusMarker = @()
        if ($null -ne $foregroundEntry) {
            try {
                $recipient = Get-RealtimeFocusedAutomationElement
                if ($null -ne $recipient -and $recipient.Current.HasKeyboardFocus -and
                    [int]$recipient.Current.ProcessId -eq [int]$foregroundEntry.pid -and
                    -not (Test-PasswordElement $recipient)) {
                    $focusIds = @(ConvertTo-FocusedRuntimeIdStrings @($recipient.GetRuntimeId()))
                    if ($focusIds.Count -gt 0) { $focusMarker = [string[]]@($focusIds) }
                }
            } catch { $focusMarker = @() }
        }
        $desktop = [ordered]@{
            virtualScreen = ConvertTo-LongRectMap $virtualScreen
            foregroundWindow = $foregroundEntry
            windows = @($windows.ToArray())
            focus = [string[]]@($focusMarker)
            elements = @()
        }
        return [pscustomobject]@{ ok = $true; desktop = $desktop }
    } catch {
        $code = Get-DesktopErrorCode $_ "action/target_not_found"
        return [pscustomobject]@{ ok = $false; errorCode = $code; error = $_.Exception.Message }
    }
}

function Get-DesktopHitInfo([int]$x, [int]$y, $operation) {
    $disableSafetyGuards = $null -ne $operation -and $operation.disable_safety_guards -eq $true
    Assert-DesktopMouseAvailable -DisableSafetyGuards:$disableSafetyGuards
    $virtualScreen = Get-VirtualScreenFrame
    if ($null -eq $virtualScreen) {
        Throw-DesktopDomainError "action/target_not_found" "Virtual screen bounds are unavailable."
    }
    if (-not $disableSafetyGuards) {
        if ($x -lt $virtualScreen.x -or $y -lt $virtualScreen.y -or $x -ge ($virtualScreen.x + $virtualScreen.width) -or $y -ge ($virtualScreen.y + $virtualScreen.height)) {
            Throw-DesktopDomainError "action/stale_target" "Desktop point is outside the current virtual screen."
        }
        if (-not (Test-DesktopPointOnMonitor $x $y)) {
            Throw-DesktopDomainError "action/stale_target" "Desktop point is not on an active monitor."
        }
    }
    $root = Get-DesktopRootWindowAtPoint $x $y
    if ($root -eq [IntPtr]::Zero) {
        Throw-DesktopDomainError "action/target_not_found" "No window is under the desktop point."
    }
    $top = $null
    foreach ($candidate in (Get-DesktopTopLevelWindows)) {
        if ($candidate.Handle -eq $root) { $top = $candidate; break }
    }
    if ($null -eq $top) {
        Throw-DesktopDomainError "action/target_not_found" "The window under the desktop point is not a visible top-level window."
    }
    if (-not $disableSafetyGuards -and (Test-DesktopWindowCloaked $root)) {
        Throw-DesktopDomainError "action/target_not_found" "The window under the desktop point is cloaked or unavailable."
    }
    # Electron's stop pill is excluded from screenshots but still receives
    # clicks. Check the live root at preflight and again before button-down,
    # never a guessed rectangle. Keep the stop control available to the user.
    if (-not $disableSafetyGuards -and (Test-DesktopStopOverlayWindow $top)) {
        Throw-DesktopDomainError "safety/protected_target" "The point hits a protected stop overlay. No click was sent. Use a different verified target or ask the user to uncover the control."
    }
    $ownPid = [int]$PID
    $pidValue = [int]$top.ProcessId
    $runtimePid = 0
    if ($null -ne $operation -and $null -ne $operation.runtime_pid) { $runtimePid = [int]$operation.runtime_pid }
    if (-not $disableSafetyGuards -and ($pidValue -le 0 -or $pidValue -eq $ownPid -or ($runtimePid -gt 0 -and $pidValue -eq $runtimePid))) {
        Throw-DesktopDomainError "safety/protected_target" "Refusing to send desktop mouse input to the runtime's own window."
    }
    $processName = Get-ProcessNameById $pidValue
    if (-not $disableSafetyGuards) {
        if ([string]::IsNullOrWhiteSpace($processName)) {
            Throw-DesktopDomainError "safety/integrity_unverifiable" "The process owning the window under the point could not be resolved; no desktop input was sent."
        }
        $ownIntegrity = [OCUWin32]::IntegrityLevel([uint32]$ownPid)
        $targetIntegrity = [OCUWin32]::IntegrityLevel([uint32]$pidValue)
        $hostIntegrity = $targetIntegrity
        if ([bool]$top.Hosted) {
            $hostIntegrity = [OCUWin32]::IntegrityLevel([uint32]$top.HostProcessId)
        }
        if ($ownIntegrity -lt 0 -or $targetIntegrity -lt 0 -or ([bool]$top.Hosted -and $hostIntegrity -lt 0)) {
            Throw-DesktopDomainError "safety/integrity_unverifiable" "Cannot verify process integrity levels for the desktop target; no desktop input was sent."
        }
        if ($targetIntegrity -gt $ownIntegrity -or $hostIntegrity -gt $ownIntegrity) {
            Throw-DesktopDomainError "safety/elevated_target" "The window under the desktop point runs at a higher integrity level (elevated/UIPI). Desktop input refused."
        }
        if (-not [bool]$top.Enabled) {
            Throw-DesktopDomainError "action/target_disabled" "The window under the desktop point is disabled."
        }
    } elseif ([string]::IsNullOrWhiteSpace($processName)) {
        $processName = ""
    }
    $bounds = Get-WindowRectFrame $root
    if ($null -eq $bounds) {
        Throw-DesktopDomainError "action/target_not_found" "The hit window bounds are unavailable."
    }
    $foregroundId = Get-DesktopForegroundRootId
    if ($foregroundId -ne 0) {
        $foregroundVisible = $false
        foreach ($candidate in [OCUWin32]::TopLevelWindows()) {
            if ([long]$candidate.Handle -eq $foregroundId) { $foregroundVisible = $true; break }
        }
        if (-not $foregroundVisible) { $foregroundId = 0 }
    }
    $hit = [ordered]@{
        windowId = [long]$root
        pid = $pidValue
        processName = $processName
        windowTitle = ConvertTo-DesktopSafeText ([string]$top.Title) 512
        windowClass = [string]$top.ClassName
        bounds = ConvertTo-LongRectMap $bounds
        enabled = [bool]$top.Enabled
        hosted = [bool]$top.Hosted
    }
    $result = [pscustomobject]@{
        virtualScreen = ConvertTo-LongRectMap $virtualScreen
        foregroundWindowId = $foregroundId
        hit = $hit
    }
    if (-not $disableSafetyGuards -and $null -ne $operation -and $null -ne $operation.expected) {
        $expected = $operation.expected
        $ev = $expected.virtualScreen
        $rv = $result.virtualScreen
        if ($null -eq $ev -or [long]$ev.x -ne [long]$rv.x -or [long]$ev.y -ne [long]$rv.y -or
            [long]$ev.width -ne [long]$rv.width -or [long]$ev.height -ne [long]$rv.height) {
            Throw-DesktopDomainError "action/stale_target" "Virtual screen geometry changed; observe the desktop again."
        }
        if ($null -ne $expected.foregroundWindowId -and [long]$expected.foregroundWindowId -ne [long]$foregroundId) {
            Throw-DesktopDomainError "action/stale_target" "Foreground window changed; observe the desktop again."
        }
        if ($null -ne $expected.hit) {
            $eh = $expected.hit
            if ([long]$eh.windowId -ne [long]$hit.windowId -or [int]$eh.pid -ne [int]$hit.pid -or
                [string]$eh.windowClass -ne [string]$hit.windowClass -or
                ($null -ne $eh.processName -and [string]$eh.processName -ne [string]$hit.processName)) {
                Throw-DesktopDomainError "action/stale_target" "The window under the desktop point changed; observe the desktop again."
            }
            $eb = $eh.bounds
            $rb = $hit.bounds
            if ($null -ne $eb -and ($null -eq $rb -or [long]$eb.x -ne [long]$rb.x -or [long]$eb.y -ne [long]$rb.y -or
                [long]$eb.width -ne [long]$rb.width -or [long]$eb.height -ne [long]$rb.height)) {
                Throw-DesktopDomainError "action/stale_target" "The hit window geometry changed; observe the desktop again."
            }
        }
    }
    return $result
}

function Get-RealtimeDesktopPreflight($operation) {
    try {
        $x = [int]$operation.x
        $y = [int]$operation.y
        $info = Get-DesktopHitInfo $x $y $operation
        $preflight = [ordered]@{
            virtualScreen = $info.virtualScreen
            foregroundWindowId = [long]$info.foregroundWindowId
            hit = $info.hit
        }
        return [pscustomobject]@{ ok = $true; phase = "preflight"; preflight = $preflight }
    } catch {
        return [pscustomobject]@{ ok = $false; phase = "preflight"; errorCode = (Get-DesktopErrorCode $_); error = $_.Exception.Message }
    }
}

function Test-DesktopDiscoveryCandidate($window, $hitInfo) {
    if ($null -eq $window) { return $false }
    $id = [long]$window.Handle
    if ($id -le 0) { return $false }
    $row = $hitInfo.hit
    if ($id -eq [long]$row.windowId) { return $false }
    $className = [string]$window.ClassName
    if ($className -in @("Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW", "tooltips_class32", "SysShadow", "IME", "MSCTFIME UI", "#32768", "ComboLBox")) { return $false }
    if ([bool]$window.Hosted -eq $false -and [int]$window.ProcessId -le 0) { return $false }
    if ([int]$window.ProcessId -eq [int]$PID) { return $false }
    if (Test-DesktopWindowCloaked $window.Handle) { return $false }
    $frame = Get-WindowRectFrame $window.Handle
    if ($null -eq $frame -or $frame.width -lt 20 -or $frame.height -lt 20) { return $false }
    if (-not (Test-FrameIntersectsVirtualScreen $frame)) { return $false }
    return $true
}

# A window is eligible to bind as a discovery candidate only when the freshly
# observed hit window still matches the pre-click hit identity and is a normal,
# visible, non-minimized, non-shell, non-tool top-level window.
function Test-DesktopEligibleHitWindow($window, $hitRow) {
    if ($null -eq $window -or $null -eq $hitRow) { return $false }
    $hitId = [long]$hitRow.windowId
    if ($hitId -le 0 -or [long]$window.Handle -ne $hitId) { return $false }
    $className = [string]$window.ClassName
    $hitClass = [string]$hitRow.windowClass
    if ([string]::IsNullOrWhiteSpace($hitClass) -or $className -ne $hitClass) { return $false }
    $pidValue = [int]$window.ProcessId
    $hitPid = [int]$hitRow.pid
    if ($pidValue -le 0 -or $hitPid -le 0 -or $pidValue -ne $hitPid -or $pidValue -eq [int]$PID) { return $false }
    $processName = [string]$hitRow.processName
    if ([string]::IsNullOrWhiteSpace($processName)) { $processName = Get-ProcessNameById $pidValue }
    if ((Get-DesktopWindowShellRole $className $processName) -ne "window") { return $false }
    if ($className -in @("Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW", "tooltips_class32", "SysShadow", "IME", "MSCTFIME UI", "#32768", "ComboLBox")) { return $false }
    if ((([uint32]$window.ExStyle) -band 0x80) -ne 0) { return $false }
    if (Test-DesktopWindowCloaked $window.Handle) { return $false }
    if (Test-DesktopWindowMinimized $window.Handle) { return $false }
    $frame = Get-WindowRectFrame $window.Handle
    if ($null -eq $frame -or $frame.width -lt 20 -or $frame.height -lt 20) { return $false }
    if (-not (Test-FrameIntersectsVirtualScreen $frame)) { return $false }
    return $true
}

# Reuse the clicked window itself as an observation target when it is still the
# foreground window with the same identity. This is only an observation
# candidate (reused=true, newWindow=false, foregroundChanged=false), never
# evidence that the click opened something.
function Get-DesktopReusableDiscoveryWindow($hitInfo, [long]$foregroundId, $byHandle) {
    if ($null -eq $hitInfo -or $null -eq $hitInfo.hit) { return $null }
    $row = $hitInfo.hit
    $hitId = [long]$row.windowId
    if ($hitId -le 0 -or $foregroundId -le 0 -or $hitId -ne $foregroundId) { return $null }
    if (-not $byHandle.ContainsKey($hitId)) { return $null }
    $window = $byHandle[$hitId]
    if (-not (Test-DesktopEligibleHitWindow $window $row)) { return $null }
    return $window
}

function Get-DesktopWindowDiscovery($beforeSet, [long]$beforeForegroundId, $hitInfo, [int]$waitMs) {
    $stopwatch = [System.Diagnostics.Stopwatch]::StartNew()
    $poll = $script:DesktopPollIntervalMs
    $candidate = $null
    $foregroundChanged = $false
    $reused = $false
    $newWindow = $false
    $hitId = [long]0
    $hitRow = $null
    if ($null -ne $hitInfo -and $null -ne $hitInfo.hit) {
        $hitRow = $hitInfo.hit
        $hitId = [long]$hitRow.windowId
    }
    while ($true) {
        $windows = Get-DesktopTopLevelWindows
        $byHandle = @{}
        foreach ($window in $windows) { $byHandle[[long]$window.Handle] = $window }
        $foregroundId = Get-DesktopForegroundRootId
        if ($foregroundId -ne 0 -and $foregroundId -ne $beforeForegroundId -and $byHandle.ContainsKey($foregroundId)) {
            $foregroundWindow = $byHandle[$foregroundId]
            if ($foregroundId -eq $hitId) {
                # Clicking a normal background window can activate that same
                # hit window; it is a real foreground activation, not an
                # unchanged-foreground reuse.
                if ($hitId -gt 0 -and (Test-DesktopEligibleHitWindow $foregroundWindow $hitRow)) {
                    $candidate = $foregroundWindow
                    $foregroundChanged = $true
                    $newWindow = -not $beforeSet.ContainsKey($foregroundId)
                    $reused = $beforeSet.ContainsKey($foregroundId)
                    break
                }
            } elseif (Test-DesktopDiscoveryCandidate $foregroundWindow $hitInfo) {
                $candidate = $foregroundWindow
                $foregroundChanged = $true
                $newWindow = -not $beforeSet.ContainsKey($foregroundId)
                $reused = $beforeSet.ContainsKey($foregroundId)
                break
            }
        }
        foreach ($window in $windows) {
            $id = [long]$window.Handle
            if ($beforeSet.ContainsKey($id)) { continue }
            if (Test-DesktopDiscoveryCandidate $window $hitInfo) {
                $candidate = $window
                $newWindow = $true
                $reused = $false
                break
            }
        }
        if ($null -ne $candidate) { break }
        $deadlineReached = ($stopwatch.ElapsedMilliseconds -ge $waitMs)
        $remaining = 0
        if (-not $deadlineReached) {
            $remaining = $waitMs - [int]$stopwatch.ElapsedMilliseconds
            if ($remaining -le 0) { $deadlineReached = $true }
        }
        if ($deadlineReached) {
            # Wait for the full discovery window first so delayed popups and
            # foreground switches still win. Only at the deadline fall back to
            # validated unchanged-foreground reuse of the clicked window.
            if ($foregroundId -ne 0 -and $foregroundId -eq $beforeForegroundId -and $hitId -gt 0 -and
                $hitId -eq $foregroundId -and $beforeSet.ContainsKey($hitId)) {
                $reuseWindow = Get-DesktopReusableDiscoveryWindow $hitInfo $foregroundId $byHandle
                if ($null -ne $reuseWindow) {
                    $candidate = $reuseWindow
                    $foregroundChanged = $false
                    $newWindow = $false
                    $reused = $true
                }
            }
            break
        }
        $sleepMs = [math]::Min($poll, $remaining)
        if ($sleepMs -gt 0) { Start-Sleep -Milliseconds ([int]$sleepMs) }
    }
    $stopwatch.Stop()
    $waited = [int]$stopwatch.ElapsedMilliseconds
    $status = "timed_out"
    if ($null -ne $candidate) { $status = "window_found" }
    elseif ($waitMs -le 0) { $status = "no_window_observed" }
    $discovery = [ordered]@{
        status = $status
        windowFound = ($null -ne $candidate)
        windowId = [long]0
        pid = [int]0
        processName = ""
        windowTitle = ""
        windowClass = ""
        bounds = $null
        reused = [bool]$reused
        newWindow = [bool]$newWindow
        foregroundChanged = [bool]$foregroundChanged
        waitedMs = $waited
        pollIntervalMs = $poll
        previousForegroundWindowId = [long]$beforeForegroundId
    }
    if ($null -ne $candidate) {
        $bounds = Get-WindowRectFrame $candidate.Handle
        $processName = Get-ProcessNameById ([int]$candidate.ProcessId)
        $discovery.windowId = [long]$candidate.Handle
        $discovery.pid = [int]$candidate.ProcessId
        $discovery.processName = $processName
        $discovery.windowTitle = ConvertTo-DesktopSafeText ([string]$candidate.Title) 200
        $discovery.windowClass = [string]$candidate.ClassName
        $discovery.bounds = ConvertTo-LongRectMap $bounds
    }
    return $discovery
}

function Wait-DesktopPointerAt([int]$targetX, [int]$targetY, [int]$timeoutMs = 200) {
    $deadline = [DateTime]::UtcNow.AddMilliseconds($timeoutMs)
    do {
        $cursor = New-Object OCUWin32+POINT
        if ([OCUWin32]::GetCursorPos([ref]$cursor)) {
            if ([math]::Abs($cursor.X - $targetX) -le 2 -and [math]::Abs($cursor.Y - $targetY) -le 2) {
                return [pscustomobject]@{ ok = $true; x = [int]$cursor.X; y = [int]$cursor.Y }
            }
        }
        Start-Sleep -Milliseconds 15
    } while ([DateTime]::UtcNow -lt $deadline)
    $last = New-Object OCUWin32+POINT
    $read = [OCUWin32]::GetCursorPos([ref]$last)
    return [pscustomobject]@{ ok = $false; read = $read; x = [int]$last.X; y = [int]$last.Y }
}

function Get-DesktopPointerTravelDurationMs([int]$fromX, [int]$fromY, [int]$toX, [int]$toY, [int]$speedPxPerSec) {
    if ($speedPxPerSec -le 0) { return 0 }
    $dx = [double]$toX - [double]$fromX
    $dy = [double]$toY - [double]$fromY
    $distance = [math]::Sqrt(($dx * $dx) + ($dy * $dy))
    if ($distance -le 0) { return 0 }
    $ms = [int][math]::Ceiling(($distance / [double]$speedPxPerSec) * 1000.0)
    if ($ms -lt 1) { return 1 }
    return $ms
}

function Move-DesktopPointerSmooth([int]$fromX, [int]$fromY, [int]$toX, [int]$toY, [int]$durationMs) {
    $steps = [int][math]::Ceiling([double]$durationMs / 16.0)
    if ($steps -lt 2) { $steps = 2 }
    for ($i = 1; $i -le $steps; $i++) {
        $t = $i / [double]$steps
        $mx = [int][math]::Round($fromX + (($toX - $fromX) * $t))
        $my = [int][math]::Round($fromY + (($toY - $fromY) * $t))
        [OCUWin32]::MouseMoveAbsolute($mx, $my)
        if ($i -lt $steps) { Start-Sleep -Milliseconds 16 }
    }
}

function Invoke-RealtimeDesktopAction($operation) {
    $clickStarted = $false
    $downSent = $false
    $upFlag = $MOUSEEVENTF_LEFTUP
    $originalPoint = $null
    try {
        $disableSafetyGuards = $null -ne $operation -and $operation.disable_safety_guards -eq $true
        $actionType = [string]$operation.action_type
        if ([string]::IsNullOrWhiteSpace($actionType)) { $actionType = "click" }
        if ($actionType -notin @("click", "hover", "drag", "move")) {
            Throw-DesktopDomainError "action/invalid_target" "Unsupported desktop mouse action."
        }
        $x = [int]$operation.x
        $y = [int]$operation.y
        $button = [string]$operation.mouse_button
        if ([string]::IsNullOrWhiteSpace($button)) { $button = "left" }
        if ($button -notin @("left", "right", "middle")) {
            Throw-DesktopDomainError "action/invalid_target" "Unsupported desktop mouse button."
        }
        $count = 1
        $durationMs = 0
        $toX = 0
        $toY = 0
        $speedPxPerSec = 0
        if ($null -ne $operation.speed_px_per_sec) {
            $speedPxPerSec = [int]$operation.speed_px_per_sec
            if ($speedPxPerSec -lt $script:DesktopMinPointerSpeedPxPerSec -or $speedPxPerSec -gt $script:DesktopMaxPointerSpeedPxPerSec) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop pointer speed is out of range."
            }
        }
        if ($actionType -eq "click") {
            $requestedCount = [int]$operation.click_count
            if ($requestedCount -gt 0) { $count = $requestedCount }
            if ($count -gt 3) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop click count must be between 1 and 3."
            }
        } elseif ($actionType -eq "hover") {
            $durationMs = $script:DesktopDefaultHoverMs
            if ($null -ne $operation.duration_ms) { $durationMs = [int]$operation.duration_ms }
            if ($durationMs -lt 0 -or $durationMs -gt $script:DesktopMaxMoveDurationMs) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop hover duration is out of range."
            }
        } elseif ($actionType -eq "move") {
            if ($speedPxPerSec -eq 0) { $speedPxPerSec = $script:DesktopDefaultMoveSpeedPxPerSec }
        } else {
            if ($null -ne $operation.duration_ms -and $speedPxPerSec -gt 0) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop drag durationMs and speedPxPerSec cannot be combined."
            }
            $durationMs = $script:DesktopDefaultDragMs
            if ($null -ne $operation.duration_ms) { $durationMs = [int]$operation.duration_ms }
            if ($durationMs -lt 1 -or $durationMs -gt $script:DesktopMaxMoveDurationMs) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop drag duration is out of range."
            }
            if ($null -eq $operation.to_x -or $null -eq $operation.to_y) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop drag requires a destination point."
            }
            $toX = [int]$operation.to_x
            $toY = [int]$operation.to_y
            if ($toX -lt -100000 -or $toX -gt 100000 -or $toY -lt -100000 -or $toY -gt 100000) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop drag destination is out of range."
            }
            if ($toX -eq $x -and $toY -eq $y) {
                Throw-DesktopDomainError "action/invalid_target" "Desktop drag destination must differ from the start point."
            }
        }
        $waitMs = $script:DesktopDefaultWaitForWindowMs
        if ($null -ne $operation.wait_for_window_ms) { $waitMs = [int]$operation.wait_for_window_ms }
        if ($waitMs -lt 0 -or $waitMs -gt $script:DesktopMaxWaitForWindowMs) {
            Throw-DesktopDomainError "action/invalid_target" "Desktop window discovery wait is out of range."
        }
        $hitInfo = Get-DesktopHitInfo $x $y $operation
        if ($actionType -eq "drag") {
            $endpointOperation = [pscustomobject]@{ runtime_pid = $operation.runtime_pid; expected = $operation.expected_endpoint; disable_safety_guards = $disableSafetyGuards }
            $null = Get-DesktopHitInfo $toX $toY $endpointOperation
        }
        $virtualKey = 1
        $downFlag = $MOUSEEVENTF_LEFTDOWN
        $upFlag = $MOUSEEVENTF_LEFTUP
        if ($button -eq "right") {
            $virtualKey = 2; $downFlag = $MOUSEEVENTF_RIGHTDOWN; $upFlag = $MOUSEEVENTF_RIGHTUP
        } elseif ($button -eq "middle") {
            $virtualKey = 4; $downFlag = $MOUSEEVENTF_MIDDLEDOWN; $upFlag = $MOUSEEVENTF_MIDDLEUP
        }
        if (-not $disableSafetyGuards -and $actionType -ne "hover" -and $actionType -ne "move" -and [OCUWin32]::GetAsyncKeyState($virtualKey) -lt 0) {
            Throw-DesktopDomainError "safety/button_already_held" "Mouse button is already held; desktop $actionType refused."
        }
        $originalPoint = New-Object OCUWin32+POINT
        if (-not [OCUWin32]::GetCursorPos([ref]$originalPoint)) {
            Throw-DesktopDomainError "safety/pointer_unavailable" "Cannot read the current pointer position."
        }
        $travelDurationMs = 0
        if ($speedPxPerSec -gt 0) {
            if ($actionType -eq "drag") {
                $travelDurationMs = Get-DesktopPointerTravelDurationMs $x $y $toX $toY $speedPxPerSec
            } else {
                $travelDurationMs = Get-DesktopPointerTravelDurationMs $originalPoint.X $originalPoint.Y $x $y $speedPxPerSec
            }
            if ($travelDurationMs -gt $script:DesktopMaxMoveDurationMs) {
                Throw-DesktopDomainError "action/invalid_target" "Requested pointer speed needs more than the maximum desktop move duration; action refused before input."
            }
            if ($actionType -eq "drag") { $durationMs = $travelDurationMs }
        }
        $beforeSet = @{}
        $beforeForegroundId = [long]$hitInfo.foregroundWindowId
        if ($actionType -eq "click") {
            foreach ($window in [OCUWin32]::TopLevelWindows()) { $beforeSet[[long]$window.Handle] = $true }
        }
        if ($actionType -eq "drag") {
            [OCUWin32]::MouseMoveAbsolute($x, $y)
        } elseif ($speedPxPerSec -gt 0 -and $travelDurationMs -gt 0) {
            Move-DesktopPointerSmooth $originalPoint.X $originalPoint.Y $x $y $travelDurationMs
        } else {
            [OCUWin32]::MouseMoveAbsolute($x, $y)
        }
        $atPoint = Wait-DesktopPointerAt $x $y
        if (-not $atPoint.ok) {
            [OCUWin32]::MouseMoveAbsolute($x, $y)
            $atPoint = Wait-DesktopPointerAt $x $y
        }
        if (-not $atPoint.ok) {
            if (-not $atPoint.read) {
                Throw-DesktopDomainError "action/pointer_move_failed" "Pointer position could not be verified after moving; no desktop $actionType was sent."
            }
            Throw-DesktopDomainError "action/pointer_move_failed" ("Pointer move was not verified at the desktop point (at {0},{1}); no desktop {2} was sent." -f $atPoint.x, $atPoint.y, $actionType)
        }
        $hitInfo = Get-DesktopHitInfo $x $y $operation
        if ($actionType -eq "move") {
            return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered"; windowDiscovery = $null }
        }
        if ($actionType -eq "hover") {
            if ($durationMs -gt 0) { Start-Sleep -Milliseconds $durationMs }
            return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered"; windowDiscovery = $null }
        }
        if ($actionType -eq "drag") {
            $clickStarted = $true
            [OCUWin32]::MouseInput($downFlag, 0)
            $downSent = $true
            Start-Sleep -Milliseconds 30
            Move-DesktopPointerSmooth $x $y $toX $toY $durationMs
            $atEnd = Wait-DesktopPointerAt $toX $toY
            if (-not $atEnd.ok) {
                if (-not $atEnd.read) {
                    Throw-DesktopDomainError "action/pointer_move_failed" "Pointer position could not be verified after dragging; releasing the button."
                }
                Throw-DesktopDomainError "action/pointer_move_failed" ("Pointer drag was not verified at the desktop destination (at {0},{1}); releasing the button." -f $atEnd.x, $atEnd.y)
            }
            Start-Sleep -Milliseconds 30
            [OCUWin32]::MouseInput($upFlag, 0)
            $downSent = $false
            return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered"; windowDiscovery = $null }
        }
        for ($i = 0; $i -lt $count; $i++) {
            if ($i -gt 0) {
                # Keep the sequence within the system double-click interval;
                # the target was validated immediately before dispatch above.
                Start-Sleep -Milliseconds 50
            }
            $clickStarted = $true
            [OCUWin32]::MouseInput($downFlag, 0)
            $downSent = $true
            Start-Sleep -Milliseconds 25
            [OCUWin32]::MouseInput($upFlag, 0)
            $downSent = $false
        }
        $discovery = Get-DesktopWindowDiscovery $beforeSet $beforeForegroundId $hitInfo $waitMs
        return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered"; windowDiscovery = $discovery }
    } catch {
        if ($downSent) {
            try { [OCUWin32]::MouseInput($upFlag, 0) } catch { }
        }
        $phase = "preflight"
        if ($clickStarted) { $phase = "dispatch" }
        if (-not $clickStarted -and $null -ne $originalPoint) {
            try { [OCUWin32]::MouseMoveAbsolute($originalPoint.X, $originalPoint.Y) }
            catch { try { [void][OCUWin32]::SetCursorPos($originalPoint.X, $originalPoint.Y) } catch { } }
        }
        return [pscustomobject]@{ ok = $false; phase = $phase; errorCode = (Get-DesktopErrorCode $_); error = $_.Exception.Message }
    }
}

# --- Realtime (Skydive) bridge operations -----------------------------------
# These operations serve the v0.1 realtime profile only. They return the
# closed observation/action shapes from docs/design-docs/skydive-realtime/
# 13-protocol-v0.1.md and never include screenshots or element value text.

function Resolve-RealtimeWindow([long]$windowId) {
    if ($windowId -gt 0) {
        return (Get-AppWindows -IncludeOwned | Where-Object { [long]$_.MainWindowHandle -eq $windowId } | Select-Object -First 1)
    }
    $foreground = [OCUWin32]::GetForegroundWindow()
    if ($foreground -eq [IntPtr]::Zero) { return $null }
    return (Get-AppWindows -IncludeOwned | Where-Object { [long]$_.MainWindowHandle -eq [long]$foreground } | Select-Object -First 1)
}

function ConvertTo-RealtimeElement($record, [long]$windowHandle) {
    $runtimeId = @()
    foreach ($part in @($record.runtimeId)) { if ($null -ne $part) { $runtimeId += [string]$part } }
    $frame = $null
    if ($null -ne $record.frame) {
        $frame = [ordered]@{
            x = [long][math]::Round([double]$record.frame.x)
            y = [long][math]::Round([double]$record.frame.y)
            width = [long][math]::Round([double]$record.frame.width)
            height = [long][math]::Round([double]$record.frame.height)
        }
    }
    $elementWindowHandle = [long]0
    $popupProperty = $record.PSObject.Properties['windowHandle']
    if ($null -ne $popupProperty -and $null -ne $popupProperty.Value -and [long]$popupProperty.Value -gt 0) {
        $elementWindowHandle = [long]$popupProperty.Value
    } elseif ([long]$record.nativeWindowHandle -gt 0 -and [long]$record.nativeWindowHandle -ne $windowHandle) {
        $elementWindowHandle = [long]$record.nativeWindowHandle
    }
    $item = [ordered]@{
        index = [int]$record.index
        runtimeId = $runtimeId
        controlType = [string]$record.controlType
        automationId = [string]$record.automationId
        nameDigest = [string]$record.nameDigest
        name = [string]$record.name
        value = [string]$record.value
        actions = @($record.actions | ForEach-Object { [string]$_ })
        frame = $frame
    }
    if ($elementWindowHandle -gt 0) { $item.windowHandle = $elementWindowHandle }
    return $item
}

function Get-RealtimeObservation($operation) {
    try {
        $windowId = [long]$operation.window_id
        $process = Resolve-RealtimeWindow $windowId
        if ($null -eq $process) {
            return [pscustomobject]@{ ok = $false; errorCode = "action/target_not_found"; error = "Target window was not found." }
        }
        $hwnd = [IntPtr][long]$process.MainWindowHandle
        $windowBounds = Get-WindowRectFrame $hwnd
        if ($null -eq $windowBounds) {
            return [pscustomobject]@{ ok = $false; errorCode = "action/target_not_found"; error = "Target window bounds are unavailable." }
        }
        Assert-WindowResponds $hwnd $process.ProcessName
        if ($process.Hosted) { Assert-WindowResponds ([IntPtr]$process.ContentWindowHandle) $process.ProcessName }
        $textLimit = [int]$operation.text_limit
        if ($textLimit -le 0) { $textLimit = $script:DefaultTextLimit }
        $maxElements = [int]$operation.max_elements
        if ($maxElements -le 0) { $maxElements = 200 }
        $root = Get-MainElement $process
        $popups = @(Get-PopupWindows $process)
        $elements = New-Object System.Collections.Generic.List[object]
        $truncated = $false
        $batch = Render-Tree $root $windowBounds $textLimit $maxElements $script:AccessibilityTreeMaxDepth
        $batchPaths = @($batch.paths)
        for ($i = 0; $i -lt $batch.records.Count; $i++) {
            $record = $batch.records[$i]
            if ([string]$record.name.EndsWith("...")) { $truncated = $true }
            $elements.Add((ConvertTo-RealtimeElement $record ([long]$process.MainWindowHandle)))
        }
        if ([bool]$batch.truncated) { $truncated = $true }
        foreach ($popup in $popups) {
            $popupHwnd = [long]$popup.MainWindowHandle
            $rootIndex = -1
            for ($i = 0; $i -lt $batch.records.Count; $i++) {
                if ([long]$batch.records[$i].nativeWindowHandle -eq $popupHwnd) { $rootIndex = $i; break }
            }
            if ($rootIndex -ge 0) {
                $rootPath = $batchPaths[$rootIndex]
                for ($i = 0; $i -lt $batch.records.Count; $i++) {
                    if ($i -eq $rootIndex -or $batchPaths[$i].StartsWith($rootPath + '/')) { $elements[$i]['windowHandle'] = $popupHwnd }
                }
                continue
            }
            $remaining = $maxElements - $elements.Count
            if ($remaining -le 0) { $truncated = $true; break }
            if ($null -eq (Get-VisiblePopupFrame ([IntPtr]$popupHwnd))) { continue }
            try {
                $popupTree = Render-Tree ([Windows.Automation.AutomationElement]::FromHandle([IntPtr]$popupHwnd)) $windowBounds $textLimit $remaining $script:AccessibilityTreeMaxDepth $elements.Count
                foreach ($record in $popupTree.records) {
                    $record | Add-Member -NotePropertyName windowHandle -NotePropertyValue $popupHwnd -Force
                    if ([string]$record.name.EndsWith("...")) { $truncated = $true }
                    $elements.Add((ConvertTo-RealtimeElement $record $popupHwnd))
                }
                if ([bool]$popupTree.truncated) { $truncated = $true }
            } catch { $truncated = $true }
        }
        $focusedSummary = ""
        $selectedText = ""
        try { $focusedSummary = [string](Get-FocusedSummary $process.Id $textLimit $root) } catch { }
        try { $selectedText = [string](Get-SelectedText $process.Id $textLimit $root) } catch { }
        if ($focusedSummary.EndsWith("...") -or $selectedText.EndsWith("...")) { $truncated = $true }
        $observation = [ordered]@{
            windowId = [long]$process.MainWindowHandle
            pid = [int]$process.Id
            windowTitle = [string]$process.MainWindowTitle
            processName = [string]$process.ProcessName
            windowClass = [string]$process.WindowClass
            windowBounds = [ordered]@{
                x = [long][math]::Round([double]$windowBounds.x)
                y = [long][math]::Round([double]$windowBounds.y)
                width = [long][math]::Round([double]$windowBounds.width)
                height = [long][math]::Round([double]$windowBounds.height)
            }
            elements = @($elements.ToArray())
            focusedSummary = $focusedSummary
            selectedText = $selectedText
        }
        if ($truncated) { $observation.treeTruncated = $true }
        return [pscustomobject]@{ ok = $true; observation = $observation }
    } catch {
        return [pscustomobject]@{ ok = $false; errorCode = "action/target_not_found"; error = $_.Exception.Message }
    }
}

function Invoke-RealtimeAction($operation) {
    $script:RealtimeActionPhase = "preflight"
    try {
        $disableSafetyGuards = $null -ne $operation -and $operation.disable_safety_guards -eq $true
        $windowId = [long]$operation.window_id
        $process = Resolve-RealtimeWindow $windowId
        if ($null -eq $process) { return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Target window is no longer available." } }
        $hwnd = [IntPtr][long]$process.MainWindowHandle
        $windowBounds = Get-WindowRectFrame $hwnd
        if ($null -eq $windowBounds) { return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Target window bounds are unavailable." } }
        if (-not $disableSafetyGuards -and $process.Enabled -eq $false) { return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Target window is disabled." } }
        if (-not $disableSafetyGuards) { Assert-InputAllowed $process }
        Assert-WindowResponds $hwnd $process.ProcessName
        if ($process.Hosted) { Assert-WindowResponds ([IntPtr]$process.ContentWindowHandle) $process.ProcessName }

        $actionType = [string]$operation.action_type
        $verifyEnter = -not $disableSafetyGuards -and $operation.verify_focused_enter -eq $true -and $actionType -eq 'press_key' -and $operation.key -eq 'enter'
        $element = $null
        if ($null -ne $operation.element) {
            if ($verifyEnter) {
                # The Go preflight already checked the UIA tree. Resolve only
                # the focused recipient and recheck its full identity at send.
                try { $element = Get-RealtimeFocusedAutomationElement } catch { $element = $null }
                if ($null -eq $element) { return [pscustomobject]@{ ok = $false; phase = 'preflight'; error = 'Enter focus could not be verified.' } }
            } else {
                $element = Find-Element $process $operation.element
            }
            if (-not $disableSafetyGuards -and $null -ne $element -and (Test-PasswordElement $element)) {
                return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Refusing to act on a password field." }
            }
        }
        if ($actionType -in @("type_text", "press_key", "set_value", "scroll") -and $null -eq $element) {
            return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "The action requires an element target." }
        }
        if ($actionType -in @("type_text", "press_key", "set_value", "scroll", "click") -and $null -eq $element -and $null -eq $operation.window_point) {
            return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "The action requires a target." }
        }

        $script:PopupTargetHwnd = [IntPtr]::Zero
        if ($null -ne $element -and $null -ne $operation.element.windowHandle -and (Test-RealtimePopupHandle $process ([long]$operation.element.windowHandle))) {
            $popupHwnd = [IntPtr][long]$operation.element.windowHandle
            $popupBounds = Get-VisiblePopupFrame $popupHwnd
            if ($null -eq $popupBounds) { return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "The popup window holding this element is no longer visible." } }
            Assert-WindowResponds $popupHwnd $process.ProcessName
            if ($null -ne $operation.element.frame -and $null -ne $windowBounds) {
                $operation.element.frame = New-Frame ($operation.element.frame.x + $windowBounds.x - $popupBounds.x) ($operation.element.frame.y + $windowBounds.y - $popupBounds.y) $operation.element.frame.width $operation.element.frame.height
            }
            $windowBounds = $popupBounds
            $hwnd = $popupHwnd
            $script:PopupTargetHwnd = $popupHwnd
        }

        $windowPoint = $operation.window_point
        $resolvePoint = {
            if ($null -ne $element -and $null -ne $operation.element.frame) { return (Get-ScreenPoint $operation.element.frame $windowBounds) }
            if ($null -ne $windowPoint) {
                return [pscustomobject]@{
                    x = [int][math]::Round($windowBounds.x + [double]$windowPoint.x)
                    y = [int][math]::Round($windowBounds.y + [double]$windowPoint.y)
                }
            }
            return $null
        }

        $script:RealtimeActionPhase = "dispatch"
        switch ($actionType) {
            "click" {
                $ownedDialog = $null -ne $process.ModalOwner -and
                    $process.WindowClass -eq "#32770" -and $hwnd -eq [IntPtr]$process.MainWindowHandle
                $clickMethod = [string]$operation.click_method
                if ([string]::IsNullOrWhiteSpace($clickMethod)) { $clickMethod = "auto" }
                $button = [string]$operation.mouse_button
                if ([string]::IsNullOrWhiteSpace($button)) { $button = "left" }
                $count = [int]$operation.click_count
                if ($count -le 0) { $count = 1 }
                if ($clickMethod -eq "accessibility") {
                    if ($null -eq $element) { throw "click_method 'accessibility' requires an element target" }
                    if (-not (Invoke-PreferredClick $element)) { throw "click_method 'accessibility' could not click the requested element" }
                } elseif ($clickMethod -eq "app_post") {
                    if ($process.Hosted) { throw "Posted input to a hosted app frame is unsupported; use accessibility." }
                    Assert-UsableWindowBounds $windowBounds
                    $point = & $resolvePoint
                    if ($null -eq $point) { throw "No target point is available for click." }
                    Send-MouseClick $hwnd $point.x $point.y $button $count $windowBounds -OwnedDialog:$ownedDialog -DisableSafetyGuards:$disableSafetyGuards
                } elseif ($clickMethod -eq "auto") {
                    $handled = $false
                    if ($null -ne $element -and $button -ne "right" -and $button -ne "middle") {
                        $handled = Invoke-PreferredClick $element
                    }
                    if (-not $handled) {
                        Assert-UsableWindowBounds $windowBounds
                        $point = & $resolvePoint
                        if ($null -eq $point) { throw "No target point is available for click." }
                        if ($process.Hosted) { throw "Posted input to a hosted app frame is unsupported; use accessibility." }
                        Send-MouseClick $hwnd $point.x $point.y $button $count $windowBounds -OwnedDialog:$ownedDialog -DisableSafetyGuards:$disableSafetyGuards
                    }
                } else {
                    throw "Invalid click_method '$clickMethod'"
                }
            }
            "type_text" {
                if (-not (Invoke-TypeText $process ([string]$operation.text))) {
                    if ($process.Hosted) { throw "Posted text to a hosted app frame is unsupported; use set_value on a supported text field." }
                    Send-Text (Get-PostedKeyTarget $hwnd) ([string]$operation.text)
                }
            }
            "press_key" {
                $key = [string]$operation.key
                if (-not $key.Contains("+") -and $process.Hosted) { throw "Posted keys to a hosted app frame are unsupported." }
                $verifyPostTarget = $null
                if ($verifyEnter) {
                    $verifyPostTarget = {
                        param($keyTarget)
                        Assert-RealtimeElementEnterTarget $process $element $operation.element $hwnd $keyTarget
                    }.GetNewClosure()
                }
                try {
                    $dispatchResult = Send-Key $hwnd $key "auto" -RealtimeChord -VerifyPostTarget $verifyPostTarget -DisableSafetyGuards:$disableSafetyGuards
                } catch {
                    if ((Get-DesktopErrorCode $_ "") -eq "action/stale_target") {
                        return [pscustomobject]@{ ok = $false; phase = "preflight"; error = $_.Exception.Message }
                    }
                    throw
                }
                $foregroundChanged = $null -ne $dispatchResult -and [bool]$dispatchResult.foregroundChanged
                return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered"; foregroundChanged = $foregroundChanged }
            }
            "set_value" {
                $valuePattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ValuePattern]::Pattern)
                if ($null -eq $valuePattern) { throw "Cannot set a value for an element that is not settable" }
                Invoke-VerifiedSetValue $valuePattern ([string]$operation.value)
            }
            "scroll" {
                $handled = $false
                if ($null -ne $element) { $handled = Invoke-Scroll $element ([string]$operation.direction) ([double]$operation.pages) }
                if (-not $handled) {
                    Assert-UsableWindowBounds $windowBounds
                    $point = & $resolvePoint
                    if ($null -eq $point) { throw "scroll requires a target point." }
                    if ($process.Hosted) { throw "Posted scroll to a hosted app frame is unsupported." }
                    Send-Scroll $hwnd $point.x $point.y ([string]$operation.direction) ([double]$operation.pages) $windowBounds -DisableSafetyGuards:$disableSafetyGuards
                }
            }
            default { throw "Unsupported realtime action type." }
        }
        return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered" }
    } catch {
        return [pscustomobject]@{ ok = $false; phase = $script:RealtimeActionPhase; error = $_.Exception.Message }
    }
}

function ConvertTo-FocusedRuntimeIdStrings($value) {
    $list = New-Object System.Collections.Generic.List[string]
    foreach ($part in @($value)) {
        if ($null -ne $part) { $list.Add([string]$part) }
    }
    return $list.ToArray()
}

function Test-FocusedRuntimeIdEqual($left, $right) {
    $leftArray = @($left)
    $rightArray = @($right)
    if ($leftArray.Count -ne $rightArray.Count) { return $false }
    for ($i = 0; $i -lt $leftArray.Count; $i++) {
        if (-not [string]::Equals([string]$leftArray[$i], [string]$rightArray[$i], [StringComparison]::Ordinal)) { return $false }
    }
    return $true
}

function Get-FocusedInputContext($operation, [int]$ownPid, [int]$runtimePid) {
    if ($null -eq $operation) { return $null }
    $windowId = [long]$operation.window_id
    $expectedPid = [int]$operation.expected_pid
    if ($windowId -le 0 -or $expectedPid -le 0 -or $expectedPid -eq $ownPid -or ($runtimePid -gt 0 -and $expectedPid -eq $runtimePid)) { return $null }
    $expectedClass = [string]$operation.expected_window_class
    $expectedProcessName = [string]$operation.expected_process_name
    if ([string]::IsNullOrWhiteSpace($expectedClass) -or [string]::IsNullOrWhiteSpace($expectedProcessName)) { return $null }
    $expectedBounds = $operation.expected_bounds
    if ($null -eq $expectedBounds) { return $null }
    foreach ($field in @("x", "y", "width", "height")) {
        if ($null -eq $expectedBounds.PSObject.Properties[$field]) { return $null }
    }
    $expectedX = [long]$expectedBounds.x
    $expectedY = [long]$expectedBounds.y
    $expectedWidth = [long]$expectedBounds.width
    $expectedHeight = [long]$expectedBounds.height
    if ($expectedWidth -le 0 -or $expectedHeight -le 0) { return $null }
    $foregroundRoot = Get-DesktopForegroundRootId
    if ($foregroundRoot -le 0 -or $foregroundRoot -ne $windowId) { return $null }
    $topWindow = $null
    foreach ($candidate in @(Get-DesktopTopLevelWindows)) {
        if ([long]$candidate.Handle -eq $windowId) { $topWindow = $candidate; break }
    }
    if ($null -eq $topWindow) { return $null }
    $processNames = @{}
    $entry = Get-DesktopWindowEntry $topWindow $processNames 0 $ownPid $runtimePid
    if ($null -eq $entry) { return $null }
    if ([int]$entry.pid -ne $expectedPid) { return $null }
    if (-not [string]::Equals([string]$entry.windowClass, $expectedClass, [StringComparison]::Ordinal)) { return $null }
    if (-not [string]::Equals([string]$entry.processName, $expectedProcessName, [StringComparison]::OrdinalIgnoreCase)) { return $null }
    if (-not [bool]$entry.enabled -or [bool]$entry.hosted) { return $null }
    if ([string]$entry.shellRole -ne "window") { return $null }
    if ([string]$entry.windowClass -in @("Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW", "tooltips_class32", "SysShadow", "IME", "MSCTFIME UI", "#32768", "ComboLBox")) { return $null }
    if ((([uint32]$topWindow.ExStyle) -band 0x80) -ne 0) { return $null }
    if (Test-DesktopWindowMinimized ([IntPtr]$windowId)) { return $null }
    if (Test-DesktopWindowCloaked ([IntPtr]$windowId)) { return $null }
    $bounds = $entry.bounds
    if ($null -eq $bounds -or [long]$bounds.x -ne $expectedX -or [long]$bounds.y -ne $expectedY -or
        [long]$bounds.width -ne $expectedWidth -or [long]$bounds.height -ne $expectedHeight) { return $null }
    $ownIntegrity = Get-ProcessIntegrityLevel $ownPid
    $targetIntegrity = Get-ProcessIntegrityLevel $expectedPid
    if ($ownIntegrity -lt 0 -or $targetIntegrity -lt 0 -or $targetIntegrity -gt $ownIntegrity) { return $null }
    $focusedHwnd = Get-DesktopFocusedWindow ([IntPtr]$windowId)
    if ($focusedHwnd -eq [IntPtr]::Zero) { return $null }
    $focusedRoot = Get-WindowRootHandle $focusedHwnd
    if ([long]$focusedRoot -ne $windowId) { return $null }
    $focused = Get-RealtimeFocusedAutomationElement
    if ($null -eq $focused) { return $null }
    try {
        $focusedCurrent = $focused.Current
        if ([int]$focusedCurrent.ProcessId -ne $expectedPid) { return $null }
        if (-not [bool]$focusedCurrent.HasKeyboardFocus) { return $null }
        if (Test-PasswordElement $focused) { return $null }
        $nativeHwnd = [long]$focusedCurrent.NativeWindowHandle
        if ($nativeHwnd -gt 0) {
            $nativeRoot = Get-WindowRootHandle ([IntPtr]$nativeHwnd)
            if ([long]$nativeRoot -ne $windowId) { return $null }
        }
        $focusIds = @(ConvertTo-FocusedRuntimeIdStrings @($focused.GetRuntimeId()))
        if ($focusIds.Count -eq 0) { return $null }
    } catch {
        return $null
    }
    return [pscustomobject]@{
        windowId = $windowId
        pid = $expectedPid
        focus = [string[]]@($focusIds)
    }
}

function Test-FocusedInputStable($operation, [int]$ownPid, [int]$runtimePid, $expectedFocus) {
    $context = Get-FocusedInputContext $operation $ownPid $runtimePid
    if ($null -eq $context) { return $false }
    return (Test-FocusedRuntimeIdEqual $context.focus $expectedFocus)
}

function Invoke-RealtimeFocusedInput($operation) {
    $preflightFailure = [pscustomobject]@{
        ok = $false
        phase = "preflight"
        error = "The focused input target changed or could not be verified; observe the window again. Nothing was sent."
    }
    $dispatchFailure = [pscustomobject]@{
        ok = $false
        phase = "dispatch"
        error = "Native focused input failed after dispatch; observe the window again."
    }
    $virtualKeys = @()
    $text = ""
    $expectedFocus = @()
    $allowWinTransition = $false
    try {
        $disableSafetyGuards = $null -ne $operation -and $operation.disable_safety_guards -eq $true
        if (-not $disableSafetyGuards -and (Test-DesktopMouseDisabled)) {
            return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Desktop input is disabled." }
        }
        if (-not (Test-DefaultInputDesktopAvailable)) {
            return [pscustomobject]@{ ok = $false; phase = "preflight"; error = "Desktop input is unavailable on the active desktop." }
        }
        if ($null -eq $operation) { return $preflightFailure }
        $phase = [string]$operation.phase
        if ($phase -notin @("preflight", "dispatch")) { return $preflightFailure }
        $actionType = [string]$operation.action_type
        if ($actionType -notin @("press_key", "type_text")) { return $preflightFailure }
        $ownPid = [int]$PID
        $runtimePid = 0
        if ($null -ne $operation.runtime_pid) { $runtimePid = [int]$operation.runtime_pid }
        if ($actionType -eq "press_key") {
            $key = [string]$operation.key
            if ([string]::IsNullOrWhiteSpace($key)) {
                return [pscustomobject]@{ ok = $false; phase = "preflight"; errorCode = "action/invalid_target"; error = "press_key requires params.key (for example enter, esc, ctrl+a, or win+r). Nothing was sent." }
            }
            try {
                if ($key.Contains("+")) {
                    $chord = Get-KeyChord $key
                    $modifiers = @($chord.Modifiers)
                    $virtualKeys = @()
                    foreach ($modifier in $modifiers) { $virtualKeys += [int]$modifier }
                    $virtualKeys += [int]$chord.BaseKey
                    # Win+R (Run) and Win+Q/Win+S (Windows Search) intentionally
                    # hand focus to the system UI. No other Win chord gets this
                    # exception; ordinary (including user-configured) app
                    # shortcuts must retain the observed focus.
                    if ($modifiers.Count -eq 1 -and [int]$modifiers[0] -eq 0x5B -and [int]$chord.BaseKey -in @(0x51, 0x52, 0x53)) { $allowWinTransition = $true }
                } else {
                    if ($key -match '(?i)^(win|windows|super|cmd|meta)$') {
                        return [pscustomobject]@{ ok = $false; phase = "preflight"; errorCode = "action/invalid_target"; error = "Bare Win is not supported. Use a chord such as win+r to open Run. Nothing was sent." }
                    }
                    $virtualKeys = @([int](Get-VirtualKey $key))
                }
            } catch {
                return [pscustomobject]@{ ok = $false; phase = "preflight"; errorCode = "action/invalid_target"; error = ([string]$_.Exception.Message) + " Nothing was sent." }
            }
            if ($virtualKeys.Count -eq 0) { return $preflightFailure }
        } else {
            $text = [string]$operation.text
            if ([string]::IsNullOrEmpty($text)) {
                return [pscustomobject]@{ ok = $false; phase = "preflight"; errorCode = "action/invalid_target"; error = "type_text requires non-empty params.text. Nothing was sent." }
            }
        }
        if ($disableSafetyGuards) {
            if ($phase -eq "preflight") {
                return [pscustomobject]@{ ok = $true; phase = "preflight"; focus = [string[]]@() }
            }
        } else {
            $context = Get-FocusedInputContext $operation $ownPid $runtimePid
            if ($null -eq $context) { return $preflightFailure }
            if ($phase -eq "preflight") {
                return [pscustomobject]@{ ok = $true; focus = [string[]]@($context.focus) }
            }
            if ($null -eq $operation.expected_focus) { return $preflightFailure }
            $expectedFocus = @(ConvertTo-FocusedRuntimeIdStrings @($operation.expected_focus))
            if ($expectedFocus.Count -eq 0 -or -not (Test-FocusedRuntimeIdEqual $context.focus $expectedFocus)) { return $preflightFailure }
            # A physically held modifier must not turn an ordinary key into
            # a different (possibly privileged) shortcut.
            foreach ($modifier in @(16,17,18,91,92)) {
                if (Test-VirtualKeyDown $modifier) { return $preflightFailure }
            }
            if ($actionType -eq "press_key") {
                foreach ($virtualKey in $virtualKeys) {
                    if (Test-VirtualKeyDown ([int]$virtualKey)) { return $preflightFailure }
                }
            }
        }
    } catch {
        return $preflightFailure
    }

    try {
        if (-not $disableSafetyGuards) {
            if (-not (Test-FocusedInputStable $operation $ownPid $runtimePid $expectedFocus)) { return $preflightFailure }
        }
        if ($actionType -eq "press_key") {
            $pressed = New-Object System.Collections.Generic.List[int]
            $primaryError = $null
            try {
                for ($i = 0; $i -lt $virtualKeys.Count; $i++) {
                    if (-not $disableSafetyGuards -and $i -gt 0 -and -not ($allowWinTransition -and $i -eq 1) -and -not (Test-FocusedInputStable $operation $ownPid $runtimePid $expectedFocus)) {
                        throw "Focused input target changed before key dispatch."
                    }
                    if ($i -gt 0) { Start-Sleep -Milliseconds 15 }
                    $virtualKey = [int]$virtualKeys[$i]
                    Send-FocusedVirtualKeyEvent $virtualKey $false
                    $pressed.Add($virtualKey)
                }
                Start-Sleep -Milliseconds 30
            } catch {
                $primaryError = $_
            } finally {
                $releaseErrors = New-Object System.Collections.Generic.List[string]
                for ($i = $pressed.Count - 1; $i -ge 0; $i--) {
                    try { Send-FocusedVirtualKeyEvent ([int]$pressed[$i]) $true } catch { $releaseErrors.Add($_.Exception.Message) }
                }
                if ($releaseErrors.Count -gt 0) { throw "Focused key release failed." }
                if ($null -ne $primaryError) { throw $primaryError }
            }
        } else {
            $chars = $text.ToCharArray()
            for ($i = 0; $i -lt $chars.Length; $i++) {
                if (-not $disableSafetyGuards -and $i -gt 0 -and -not (Test-FocusedInputStable $operation $ownPid $runtimePid $expectedFocus)) {
                    throw "Focused input target changed during text dispatch."
                }
                $charCode = [int]$chars[$i]
                try {
                    Send-FocusedUnicodeKeyEvent $charCode $false
                } finally {
                    Send-FocusedUnicodeKeyEvent $charCode $true
                }
            }
        }
        return [pscustomobject]@{ ok = $true; phase = "dispatch"; delivered = "delivered" }
    } catch {
        return $dispatchFailure
    }
}

if ($Serve) {
    # Run the same dispatch block as a one-shot call, found in this script's own syntax tree, in script scope.
    # The bridge sends one operation per process, so each call starts with fresh UI Automation state.
    $selfTokens = $null; $selfErrors = $null
    $selfAst = [System.Management.Automation.Language.Parser]::ParseFile($PSCommandPath, [ref]$selfTokens, [ref]$selfErrors)
    $dispatchAst = @($selfAst.EndBlock.Statements | Where-Object {
        $_ -is [System.Management.Automation.Language.TryStatementAst] -and $_.Body.Extent.Text -match '\$operation\.tool'
    })
    if ($dispatchAst.Count -ne 1) { throw "Serve mode could not find the operation dispatch block" }
    $dispatchBlock = [scriptblock]::Create($dispatchAst[0].Extent.Text)
    $responsePrefix = [string][char]0x1E + "OCU "
    $stdin = New-Object System.IO.StreamReader ([Console]::OpenStandardInput()), (New-Object System.Text.UTF8Encoding $false)
    $stdout = [Console]::Out
    $stdout.WriteLine($responsePrefix + '{"ok":true,"ready":true}')
    $stdout.Flush()
    # A name of its own: tests load the definitions that come before the one-shot operation line below.
    while ($null -ne ($requestLine = $stdin.ReadLine())) {
        if ([string]::IsNullOrWhiteSpace($requestLine)) { continue }
        $response = $null
        try {
            $operation = $requestLine | ConvertFrom-Json
            # Discard stray pipeline output so only the response line reaches the bridge.
            . $dispatchBlock | Out-Null
        } catch {
            $response = [pscustomobject]@{ ok = $false; error = $_.Exception.Message }
        }
        if ($null -eq $response) { $response = [pscustomobject]@{ ok = $false; error = "The operation produced no response" } }
        $stdout.WriteLine($responsePrefix + ($response | ConvertTo-Json -Depth 50 -Compress))
        $stdout.Flush()
        break
    }
    exit 0
}

# Read the operation file as UTF-8 explicitly. Windows PowerShell 5.1's
# Get-Content defaults to the system ANSI code page (e.g. GBK on Chinese
# systems) for files without a BOM, which corrupts non-ASCII input such as
# Chinese text passed to set_value/type_text.
$operationJson = [System.IO.File]::ReadAllText($OperationPath, [System.Text.Encoding]::UTF8)
$operation = $operationJson | ConvertFrom-Json

try {
    if ($operation.tool -eq "realtime_observe") {
        $response = Get-RealtimeObservation $operation
    } elseif ($operation.tool -eq "realtime_desktop_observe") {
        $response = Get-RealtimeDesktopObservation $operation
    } elseif ($operation.tool -eq "realtime_desktop_preflight") {
        $response = Get-RealtimeDesktopPreflight $operation
    } elseif ($operation.tool -eq "realtime_desktop_action") {
        $response = Invoke-RealtimeDesktopAction $operation
    } elseif ($operation.tool -eq "realtime_action") {
        $response = Invoke-RealtimeAction $operation
    } elseif ($operation.tool -eq "realtime_focused_input") {
        $response = Invoke-RealtimeFocusedInput $operation
    } elseif ($operation.tool -eq "realtime_input_guard") {
        $response = Get-RealtimeInputGuard $operation
    } elseif ($operation.tool -eq "list_apps") {
        $response = [pscustomobject]@{ ok = $true; text = (List-Apps) }
    } elseif ($operation.tool -eq "list_windows") {
        $response = [pscustomobject]@{ ok = $true; text = (List-Windows ([string]$operation.app)) }
    } elseif ($operation.tool -eq "get_app_state") {
        $observation = Resolve-ObservationOptions $operation
        $response = [pscustomobject]@{ ok = $true; snapshot = (Build-Snapshot $operation.app (Resolve-TextLimit $operation.text_limit) ([int]$operation.max_tree_nodes) ([int]$operation.max_tree_depth) $observation.include_ax $observation.include_screenshot ([long]$operation.window_id)) }
    } else {
        # Act on the window the caller observed (window_id), not whichever window of the app is now on top.
        $process = if ([long]$operation.window_id -gt 0) { Resolve-WindowById $operation.app ([long]$operation.window_id) } else { Resolve-App $operation.app }
        $hwnd = [IntPtr]$process.MainWindowHandle
        if (($operation.expected_pid -gt 0 -and $process.Id -ne $operation.expected_pid) -or
            ($operation.windowHandle -gt 0 -and [long]$hwnd -ne $operation.windowHandle)) {
            throw "Target process/window changed; run get_app_state before acting."
        }
        if ($process.Enabled -eq $false) { throw "Target window is disabled and no active modal window was found; observe the app again before input." }
        if ($null -ne $process.ModalOwner) { Assert-InputAllowed $process.ModalOwner }
        Assert-InputAllowed $process
        # Before anything is sent: input posted to a hung window waits in its queue and lands whenever it recovers.
        Assert-WindowResponds $hwnd $process.ProcessName
        if ($process.Hosted) { Assert-WindowResponds ([IntPtr]$process.ContentWindowHandle) $process.ProcessName }
        $windowBounds = $operation.windowBounds
        $element = Find-Element $process $operation.element
        if ($null -ne $element -and $null -ne $operation.element.windowHandle -and [long]$operation.element.windowHandle -gt 0 -and [long]$operation.element.windowHandle -ne [long]$hwnd) {
            # A popup element: its frame is relative to the observed window. Re-express it relative to the popup
            # and deliver any posted fallback to the popup's HWND.
            $popupHwnd = [IntPtr][long]$operation.element.windowHandle
            $popupBounds = Get-VisiblePopupFrame $popupHwnd
            if ($null -eq $popupBounds) { throw "The popup window holding element $($operation.element.index) is no longer visible. Run get_app_state again; nothing was sent." }
            Assert-WindowResponds $popupHwnd $process.ProcessName
            if ($null -ne $operation.element.frame -and $null -ne $windowBounds) {
                $operation.element.frame = New-Frame ($operation.element.frame.x + $windowBounds.x - $popupBounds.x) ($operation.element.frame.y + $windowBounds.y - $popupBounds.y) $operation.element.frame.width $operation.element.frame.height
            }
            $windowBounds = $popupBounds
            $hwnd = $popupHwnd
            $script:PopupTargetHwnd = $popupHwnd
        }

        switch ($operation.tool) {
            "click" {
                $ownedDialog = $null -ne $process.ModalOwner -and
                    $process.WindowClass -eq "#32770" -and $hwnd -eq [IntPtr]$process.MainWindowHandle
                $clickMethod = [string]$operation.click_method
                if ([string]::IsNullOrWhiteSpace($clickMethod)) { $clickMethod = "auto" }

                if ($clickMethod -eq "accessibility") {
                    if ($null -eq $element) { throw "click_method 'accessibility' requires element_index" }
                    if ($operation.mouse_button -eq "right" -or $operation.mouse_button -eq "middle") {
                        throw "click_method 'accessibility' does not support mouse_button '$($operation.mouse_button)'"
                    }
                    if (-not (Invoke-PreferredClick $element)) {
                        throw "click_method 'accessibility' could not click the requested element"
                    }
                } elseif ($clickMethod -eq "app_post") {
                    if ($process.Hosted) { throw "Posted input to a hosted app frame is unsupported; use accessibility or explicitly enabled global input." }
                    Assert-UsableWindowBounds $windowBounds
                    if ($null -ne $operation.element -and $null -ne $operation.element.frame) {
                        $point = Get-ScreenPoint $operation.element.frame $windowBounds
                    } else {
                        $point = [pscustomobject]@{
                            x = [int][math]::Round($windowBounds.x + [double]$operation.x)
                            y = [int][math]::Round($windowBounds.y + [double]$operation.y)
                        }
                    }
                    if ($null -ne $operation.element) { $point = Resolve-GlobalElementPoint $element $operation.element $windowBounds }
                    Send-MouseClick $hwnd $point.x $point.y $operation.mouse_button ([int]$operation.click_count) $windowBounds -OwnedDialog:$ownedDialog
                } elseif ($clickMethod -eq "global") {
                    if (-not (Test-GlobalPointerFallbackEnabled)) {
                        throw "click_method 'global' requires OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1 because it may move the system pointer and change foreground focus"
                    }
                    Assert-UsableWindowBounds $windowBounds
                    if ($null -ne $operation.element -and $null -ne $operation.element.frame) {
                        $point = Get-ScreenPoint $operation.element.frame $windowBounds
                    } else {
                        $point = [pscustomobject]@{
                            x = [int][math]::Round($windowBounds.x + [double]$operation.x)
                            y = [int][math]::Round($windowBounds.y + [double]$operation.y)
                        }
                    }
                    if ($null -ne $operation.element) { $point = Resolve-GlobalElementPoint $element $operation.element $windowBounds }
                    Send-GlobalMouseClick $hwnd $point.x $point.y $operation.mouse_button ([int]$operation.click_count) $windowBounds
                } elseif ($clickMethod -eq "sky_click") {
                    throw "click_method 'sky_click' is not supported on Windows"
                } elseif ($clickMethod -eq "auto") {
                    $handled = $false
                    if ($null -ne $element -and $operation.mouse_button -ne "right" -and $operation.mouse_button -ne "middle") {
                        $handled = Invoke-PreferredClick $element
                    }
                    if (-not $handled) {
                        Assert-UsableWindowBounds $windowBounds
                        if ($null -ne $operation.element -and $null -ne $operation.element.frame) {
                            $point = Get-ScreenPoint $operation.element.frame $windowBounds
                        } else {
                            $point = [pscustomobject]@{
                                x = [int][math]::Round($windowBounds.x + [double]$operation.x)
                                y = [int][math]::Round($windowBounds.y + [double]$operation.y)
                            }
                        }
                        if (Test-GlobalPointerFallbackEnabled) {
                            if ($null -ne $operation.element) { $point = Resolve-GlobalElementPoint $element $operation.element $windowBounds }
                            Send-GlobalMouseClick $hwnd $point.x $point.y $operation.mouse_button ([int]$operation.click_count) $windowBounds
                        } else {
                            if ($null -ne $operation.element) { $point = Resolve-GlobalElementPoint $element $operation.element $windowBounds }
                            if ($process.Hosted) { throw "Posted input to a hosted app frame is unsupported; use accessibility or explicitly enabled global input." }
                            Send-MouseClick $hwnd $point.x $point.y $operation.mouse_button ([int]$operation.click_count) $windowBounds -OwnedDialog:$ownedDialog
                        }
                    }
                } else {
                    throw "Invalid click_method '$clickMethod'"
                }
            }
            "perform_secondary_action" {
                if ($null -eq $element) { throw "unknown element_index '$($operation.element.index)'" }
                Invoke-SecondaryAction $element $operation.action
            }
            "scroll" {
                $handled = $false
                if ($null -ne $element) {
                    $handled = Invoke-Scroll $element $operation.direction ([double]$operation.pages)
                }
                if (-not $handled) {
                    Assert-UsableWindowBounds $windowBounds
                    $point = Get-ScreenPoint $operation.element.frame $windowBounds
                    if (Test-GlobalPointerFallbackEnabled) { $point = Resolve-GlobalElementPoint $element $operation.element $windowBounds }
                    if ($process.Hosted -and -not (Test-GlobalPointerFallbackEnabled)) { throw "Posted scroll to a hosted app frame is unsupported; use a ScrollPattern element or explicitly enabled global input." }
                    Send-Scroll $hwnd $point.x $point.y $operation.direction ([double]$operation.pages) $windowBounds
                }
            }
            "drag" {
                Assert-UsableWindowBounds $windowBounds
                Send-Drag $hwnd ([int][math]::Round($windowBounds.x + [double]$operation.from_x)) ([int][math]::Round($windowBounds.y + [double]$operation.from_y)) ([int][math]::Round($windowBounds.x + [double]$operation.to_x)) ([int][math]::Round($windowBounds.y + [double]$operation.to_y)) $windowBounds
            }
            "type_text" {
                if (-not (Invoke-TypeText $process $operation.text)) {
                    if ($process.Hosted) { throw "Posted text to a hosted app frame is unsupported; use set_value on a supported text field." }
                    Send-Text (Get-PostedKeyTarget $hwnd) $operation.text
                }
            }
            "press_key" {
                if ($process.Hosted -and $operation.key_method -ne "global") { throw "Posted keys to a hosted app frame are unsupported; use key_method=global with global input explicitly enabled." }
                Send-Key $hwnd $operation.key $operation.key_method
            }
            "set_value" {
                if ($null -eq $element) { throw "unknown element_index '$($operation.element.index)'" }
                $valuePattern = Get-CurrentPatternOrNull $element ([Windows.Automation.ValuePattern]::Pattern)
                if ($null -eq $valuePattern) {
                    throw "Cannot set a value for an element that is not settable"
                }
                Invoke-VerifiedSetValue $valuePattern ([string]$operation.value)
            }
            default {
                throw "unsupportedTool(`"$($operation.tool)`")"
            }
        }

        if ([bool]$operation.skip_post_snapshot) {
            $response = [pscustomobject]@{ ok = $true }
        } else {
            Start-Sleep -Milliseconds 120
            # The action has been delivered. Failing to read the window afterwards (the click closed it) does not
            # undo it, and reporting the action as failed invites a retry that acts twice.
            try {
                $response = [pscustomobject]@{ ok = $true; snapshot = (Build-Snapshot $operation.app -WindowId ([long]$operation.window_id) -FallBackToApp) }
            } catch {
                $response = [pscustomobject]@{ ok = $true; observationError = $_.Exception.Message }
            }
        }
    }
} catch {
    $message = $_.Exception.Message
    if (-not [string]::IsNullOrWhiteSpace($_.ScriptStackTrace)) {
        $message = "$message at $($_.ScriptStackTrace)"
    }
    $response = [pscustomobject]@{ ok = $false; error = $message }
}

$response | ConvertTo-Json -Depth 50 -Compress

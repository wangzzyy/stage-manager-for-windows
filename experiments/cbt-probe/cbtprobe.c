#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>

#define HCBT_MINMAX 1
#define SW_MINIMIZE 6

// Writable DLL data section is shared by the injector and the target process.
// This lets the injected CBT callback identify the exact managed HWND without
// synchronous IPC or calling back into the Stage Manager process.
#pragma data_seg(".shared")
static HWND g_target_hwnd = NULL;
#pragma data_seg()
#pragma comment(linker, "/SECTION:.shared,RWS")

static HINSTANCE g_module;
static HHOOK g_hook;

static void Trace(HWND hwnd, UINT command, BOOL blocked) {
    char line[512];
    POINT pt = {0, 0};
    GetCursorPos(&pt);
    _snprintf_s(line, sizeof(line), _TRUNCATE,
        "[CBT-BLOCK] tick=%llu pid=%lu tid=%lu hwnd=%p command=%u blocked=%u cursor=(%ld,%ld) foreground=%p\n",
        (unsigned long long)GetTickCount64(), GetCurrentProcessId(),
        GetCurrentThreadId(), hwnd, command, blocked, pt.x, pt.y,
        GetForegroundWindow());
    OutputDebugStringA(line);
}

static LRESULT CALLBACK CbtProc(int code, WPARAM wParam, LPARAM lParam) {
    if (code == HCBT_MINMAX) {
        HWND hwnd = (HWND)wParam;
        UINT command = (UINT)((ULONG_PTR)lParam & 0xFFFF);
        if (command == SW_MINIMIZE && hwnd == g_target_hwnd) {
            Trace(hwnd, command, TRUE);
            return 1; // Prevent every minimize request for this exact HWND.
        }
    }
    return CallNextHookEx(NULL, code, wParam, lParam);
}

__declspec(dllexport) DWORD WINAPI ProbeInstall(HWND hwnd) {
    DWORD pid = 0;
    DWORD tid = GetWindowThreadProcessId(hwnd, &pid);
    if (!tid || !IsWindow(hwnd) || !g_module) return 0;
    if (g_hook) UnhookWindowsHookEx(g_hook);

    g_target_hwnd = hwnd;
    SetLastError(0);
    g_hook = SetWindowsHookExW(WH_CBT, CbtProc, g_module, tid);
    if (!g_hook) {
        g_target_hwnd = NULL;
        return 0;
    }
    return tid;
}

__declspec(dllexport) BOOL WINAPI ProbeUninstall(void) {
    BOOL ok = TRUE;
    if (g_hook) {
        ok = UnhookWindowsHookEx(g_hook);
        g_hook = NULL;
    }
    g_target_hwnd = NULL;
    return ok;
}

BOOL WINAPI DllMain(HINSTANCE instance, DWORD reason, LPVOID reserved) {
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) {
        g_module = instance;
        DisableThreadLibraryCalls(instance);
    }
    return TRUE;
}

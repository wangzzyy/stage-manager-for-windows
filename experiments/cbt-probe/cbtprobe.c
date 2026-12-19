#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>

// Writable DLL data section is shared by the injector and every process into
// which this exact DLL image is mapped. Only handles/integers cross processes.
#pragma data_seg(".shared")
static HWND g_target_hwnd = NULL;
static HWND g_notify_hwnd = NULL;
#pragma data_seg()
#pragma comment(linker, "/SECTION:.shared,RWS")

#define WM_CBT_PROBE_NOTIFY (WM_APP + 0x341)

static HINSTANCE g_module;
static HHOOK g_hook;

static void Trace(const char *event, int code, HWND hwnd, LPARAM lParam, BOOL notified, DWORD winerr) {
    char line[640];
    _snprintf_s(line, sizeof(line), _TRUNCATE,
        "[%s] tick=%llu pid=%lu tid=%lu code=%d hwnd=%p lParam=%p target=%p notify=%p posted=%u winerr=%lu\n",
        event, (unsigned long long)GetTickCount64(), GetCurrentProcessId(),
        GetCurrentThreadId(), code, hwnd, (void *)(ULONG_PTR)lParam,
        g_target_hwnd, g_notify_hwnd, notified, winerr);
    OutputDebugStringA(line);
}

static LRESULT CALLBACK CbtProc(int code, WPARAM wParam, LPARAM lParam) {
    HWND hwnd = (HWND)wParam;
    if (code == HCBT_MINMAX) {
        UINT command = (UINT)((ULONG_PTR)lParam & 0xFFFF);
        if (command == SW_MINIMIZE && hwnd == g_target_hwnd) {
            // Queue the notification before blocking. If the host is gone,
            // UIPI rejects the message, or its queue is unavailable, fail
            // open and let Windows perform the native minimize operation.
            BOOL posted = FALSE;
            DWORD winerr = ERROR_INVALID_WINDOW_HANDLE;
            if (g_notify_hwnd) {
                SetLastError(ERROR_SUCCESS);
                posted = PostMessageW(g_notify_hwnd, WM_CBT_PROBE_NOTIFY,
                    (WPARAM)command, (LPARAM)hwnd);
                winerr = posted ? ERROR_SUCCESS : GetLastError();
            }
            Trace(posted ? "CBT-NOTIFY-POSTED" : "CBT-NOTIFY-FAILED",
                code, hwnd, lParam, posted, winerr);
            if (posted) {
                Trace("CBT-BLOCK", code, hwnd, lParam, TRUE, ERROR_SUCCESS);
                return 1;
            }
        }
    }
    return CallNextHookEx(NULL, code, wParam, lParam);
}

__declspec(dllexport) DWORD WINAPI ProbeInstall(HWND target, HWND notify) {
    DWORD pid = 0;
    DWORD tid = GetWindowThreadProcessId(target, &pid);
    if (!tid || !IsWindow(target) || !IsWindow(notify) || !g_module) return 0;
    if (g_hook) UnhookWindowsHookEx(g_hook);

    g_target_hwnd = target;
    g_notify_hwnd = notify;
    SetLastError(0);
    g_hook = SetWindowsHookExW(WH_CBT, CbtProc, g_module, tid);
    if (!g_hook) {
        g_target_hwnd = NULL;
        g_notify_hwnd = NULL;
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
    g_notify_hwnd = NULL;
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

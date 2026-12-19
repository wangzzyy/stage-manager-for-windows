#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <wchar.h>

typedef DWORD (WINAPI *ProbeInstallFn)(HWND, HWND);
typedef BOOL (WINAPI *ProbeUninstallFn)(void);

#define WM_CBT_PROBE_NOTIFY (WM_APP + 0x341)

static DWORD g_main_tid;

static LRESULT CALLBACK ProbeWindowProc(HWND hwnd, UINT msg, WPARAM wParam, LPARAM lParam) {
    if (msg == WM_CBT_PROBE_NOTIFY) {
        wprintf(L"[CBT-NOTIFY] target=%p command=%u received_on_pid=%lu tid=%lu\n",
            (void *)(ULONG_PTR)lParam, (UINT)wParam, GetCurrentProcessId(), GetCurrentThreadId());
        fflush(stdout);
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wParam, lParam);
}

static BOOL WINAPI OnConsole(DWORD type) {
    if (type == CTRL_C_EVENT || type == CTRL_BREAK_EVENT || type == CTRL_CLOSE_EVENT) {
        PostThreadMessageW(g_main_tid, WM_QUIT, 0, 0);
        return TRUE;
    }
    return FALSE;
}

int wmain(int argc, wchar_t **argv) {
    if (argc != 2) {
        fwprintf(stderr, L"Usage: StageManagerCbtProbe.exe <HWND>\n");
        fwprintf(stderr, L"WARNING: a successful notification blocks minimize until Ctrl+C.\n");
        return 2;
    }

    HWND target = (HWND)(ULONG_PTR)_wcstoui64(argv[1], NULL, 0);
    if (!target || !IsWindow(target)) {
        fwprintf(stderr, L"Invalid or stale HWND: %ls\n", argv[1]);
        return 3;
    }
    DWORD targetPid = 0;
    DWORD targetTid = GetWindowThreadProcessId(target, &targetPid);
    if (!targetTid) return 3;

    WNDCLASSW wc = {0};
    wc.lpfnWndProc = ProbeWindowProc;
    wc.hInstance = GetModuleHandleW(NULL);
    wc.lpszClassName = L"StageManagerCbtProbeNotifyWindow";
    if (!RegisterClassW(&wc) && GetLastError() != ERROR_CLASS_ALREADY_EXISTS) {
        fwprintf(stderr, L"RegisterClass failed: %lu\n", GetLastError());
        return 4;
    }
    HWND notify = CreateWindowExW(0, wc.lpszClassName, L"", 0,
        0, 0, 0, 0, HWND_MESSAGE, NULL, wc.hInstance, NULL);
    if (!notify) {
        fwprintf(stderr, L"CreateWindowEx(message-only) failed: %lu\n", GetLastError());
        return 4;
    }

    // UIPI blocks many cross-integrity-level window messages by default.
    // Allow only this probe's private notification on this one message-only
    // window; do not weaken the process-wide message filter.
    SetLastError(ERROR_SUCCESS);
    BOOL filterAllowed = ChangeWindowMessageFilterEx(
        notify, WM_CBT_PROBE_NOTIFY, MSGFLT_ALLOW, NULL);
    DWORD filterError = filterAllowed ? ERROR_SUCCESS : GetLastError();
    wprintf(L"UIPI message filter: allowed=%u error=%lu message=0x%04X hwnd=%p\\n",
        filterAllowed, filterError, WM_CBT_PROBE_NOTIFY, notify);
    fflush(stdout);

    wchar_t path[MAX_PATH];
    DWORD n = GetModuleFileNameW(NULL, path, MAX_PATH);
    if (!n || n >= MAX_PATH) return 5;
    wchar_t *slash = wcsrchr(path, L'\\');
    if (!slash) return 5;
    wcscpy_s(slash + 1, MAX_PATH - (size_t)(slash + 1 - path), L"StageManagerCbtProbe.dll");

    HMODULE dll = LoadLibraryW(path);
    if (!dll) {
        fwprintf(stderr, L"LoadLibrary failed: %lu\n", GetLastError());
        return 6;
    }
    ProbeInstallFn install = (ProbeInstallFn)GetProcAddress(dll, "ProbeInstall");
    ProbeUninstallFn uninstall = (ProbeUninstallFn)GetProcAddress(dll, "ProbeUninstall");
    if (!install || !uninstall) {
        fwprintf(stderr, L"Probe exports missing: %lu\n", GetLastError());
        FreeLibrary(dll);
        return 7;
    }

    DWORD tid = install(target, notify);
    if (!tid) {
        fwprintf(stderr, L"SetWindowsHookEx(WH_CBT) failed for HWND %p: %lu\n", target, GetLastError());
        FreeLibrary(dll);
        return 8;
    }

    g_main_tid = GetCurrentThreadId();
    SetConsoleCtrlHandler(OnConsole, TRUE);
    wprintf(L"CBT hook installed: target=%p PID=%lu TID=%lu notify_window=%p.\n",
        target, targetPid, tid, notify);
    wprintf(L"Try title-bar, keyboard, system-menu, and programmatic minimize.\n");
    wprintf(L"A [CBT-NOTIFY] line means the cross-process notification reached this host.\n");
    wprintf(L"Press Ctrl+C to uninstall.\n");
    fflush(stdout);

    MSG msg;
    while (GetMessageW(&msg, NULL, 0, 0) > 0) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
    }

    uninstall();
    DestroyWindow(notify);
    FreeLibrary(dll);
    wprintf(L"Hook removed; native minimize behavior restored.\n");
    return 0;
}

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <wchar.h>
typedef DWORD (WINAPI *ProbeInstallFn)(HWND);
typedef BOOL (WINAPI *ProbeUninstallFn)(void);
static volatile LONG g_stop = 0;
static BOOL WINAPI OnConsole(DWORD type) {
    if (type == CTRL_C_EVENT || type == CTRL_BREAK_EVENT || type == CTRL_CLOSE_EVENT) { InterlockedExchange(&g_stop, 1); return TRUE; }
    return FALSE;
}
int wmain(int argc, wchar_t **argv) {
    if (argc != 2) { fwprintf(stderr,L"Usage: StageManagerCbtProbe.exe <HWND>\nUse hexadecimal HWND from Stage Manager log, e.g. 0x20772.\n"); return 2; }
    HWND hwnd = (HWND)(ULONG_PTR)_wcstoui64(argv[1],NULL,0);
    if (!hwnd || !IsWindow(hwnd)) { fwprintf(stderr,L"Invalid or stale HWND: %ls\n",argv[1]); return 3; }
    DWORD targetPid=0, targetTid=GetWindowThreadProcessId(hwnd,&targetPid); if (!targetTid) return 3;
    wchar_t path[MAX_PATH]; DWORD n=GetModuleFileNameW(NULL,path,MAX_PATH); if (!n || n>=MAX_PATH) return 4;
    wchar_t *slash=wcsrchr(path,L'\\'); if (!slash) return 4;
    wcscpy_s(slash+1,MAX_PATH-(size_t)(slash+1-path),L"StageManagerCbtProbe.dll");
    HMODULE dll=LoadLibraryW(path); if (!dll) { fwprintf(stderr,L"LoadLibrary failed: %lu\n",GetLastError()); return 5; }
    ProbeInstallFn install=(ProbeInstallFn)GetProcAddress(dll,"ProbeInstall");
    ProbeUninstallFn uninstall=(ProbeUninstallFn)GetProcAddress(dll,"ProbeUninstall");
    if (!install || !uninstall) { fwprintf(stderr,L"Probe exports missing: %lu\n",GetLastError()); FreeLibrary(dll); return 6; }
    DWORD tid=install(hwnd);
    if (!tid) { fwprintf(stderr,L"SetWindowsHookEx(WH_CBT) failed for HWND %p: %lu\n",hwnd,GetLastError()); FreeLibrary(dll); return 7; }
    wprintf(L"Installed thread-specific WH_CBT probe: HWND=%p target PID=%lu TID=%lu\n",hwnd,targetPid,tid);
    wprintf(L"Capture Win32 debug output with Sysinternals DebugView (Capture Win32).\nReproduce minimize click; press Ctrl+C here to uninstall.\n");
    SetConsoleCtrlHandler(OnConsole,TRUE);
    while (!InterlockedCompareExchange(&g_stop,0,0)) Sleep(100);
    uninstall(); FreeLibrary(dll); return 0;
}

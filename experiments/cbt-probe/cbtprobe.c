#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#define HCBT_MINMAX 1
#define HCBT_SYSCOMMAND 8
#define SC_MINIMIZE 0xF020
static HINSTANCE g_module;
static HHOOK g_hook;
static void Trace(const char *kind, HWND hwnd, UINT value, LPARAM lp) {
    char line[768]; POINT pt = {0,0}; GetCursorPos(&pt);
    _snprintf_s(line, sizeof(line), _TRUNCATE,
      "[CBT-PROBE] tick=%llu pid=%lu tid=%lu event=%s hwnd=%p value=0x%04X lParam=0x%llX cursor=(%ld,%ld) active=%p foreground=%p\n",
      (unsigned long long)GetTickCount64(), GetCurrentProcessId(), GetCurrentThreadId(),
      kind, hwnd, value, (unsigned long long)(ULONG_PTR)lp, pt.x, pt.y, GetActiveWindow(), GetForegroundWindow());
    OutputDebugStringA(line);
}
static LRESULT CALLBACK CbtProc(int code, WPARAM wParam, LPARAM lParam) {
    if (code >= 0) {
      if (code == HCBT_MINMAX) Trace("HCBT_MINMAX", (HWND)wParam, (UINT)((ULONG_PTR)lParam & 0xFFFF), lParam);
      else if (code == HCBT_SYSCOMMAND && (((UINT_PTR)wParam & 0xFFF0) == SC_MINIMIZE))
        Trace("HCBT_SYSCOMMAND/SC_MINIMIZE", GetActiveWindow(), (UINT)((UINT_PTR)wParam & 0xFFF0), lParam);
    }
    return CallNextHookEx(g_hook, code, wParam, lParam);
}
__declspec(dllexport) DWORD WINAPI ProbeInstall(HWND hwnd) {
    DWORD pid = 0, tid = GetWindowThreadProcessId(hwnd, &pid);
    if (!tid || !IsWindow(hwnd) || !g_module) return 0;
    if (g_hook) UnhookWindowsHookEx(g_hook);
    SetLastError(0); g_hook = SetWindowsHookExW(WH_CBT, CbtProc, g_module, tid);
    return g_hook ? tid : 0;
}
__declspec(dllexport) BOOL WINAPI ProbeUninstall(void) {
    BOOL ok = TRUE; if (g_hook) { ok = UnhookWindowsHookEx(g_hook); g_hook = NULL; } return ok;
}
BOOL WINAPI DllMain(HINSTANCE instance, DWORD reason, LPVOID reserved) {
    (void)reserved; if (reason == DLL_PROCESS_ATTACH) { g_module = instance; DisableThreadLibraryCalls(instance); } return TRUE;
}

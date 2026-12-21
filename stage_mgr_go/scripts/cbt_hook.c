#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#define WM_CBT_MINIMIZE_NOTIFY (WM_APP + 0x342)
#define CBT_TARGET_CAPACITY 512
typedef struct CbtTarget {
    volatile LONG thread_id;
    volatile LONG_PTR hwnd;
    volatile LONG_PTR notify;
    volatile LONG64 token;
    volatile LONG bypass;
    volatile LONG pending;
    volatile LONG native_minimize;
} CbtTarget;
#pragma section(".shared", read, write, shared)
__declspec(allocate(".shared")) static CbtTarget g_targets[CBT_TARGET_CAPACITY] = { 0 };
#pragma comment(linker, "/SECTION:.shared,RWS")
static BOOL ConsumeBypass(CbtTarget *target) {
    LONG current = InterlockedCompareExchange(&target->bypass, 0, 0);
    while (current > 0) {
        LONG previous = InterlockedCompareExchange(&target->bypass, current - 1, current);
        if (previous == current) return TRUE;
        current = previous;
    }
    return FALSE;
}
__declspec(dllexport) BOOL WINAPI CbtSetTarget(DWORD thread_id, HWND hwnd, HWND notify, ULONG_PTR token) {
    if (!thread_id || !hwnd || !notify || !token) return FALSE;
    LONG slot = -1;
    for (LONG i = 0; i < CBT_TARGET_CAPACITY; ++i) {
        LONG current = InterlockedCompareExchange(&g_targets[i].thread_id, 0, 0);
        HWND current_hwnd = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&g_targets[i].hwnd, NULL, NULL);
        if (current == (LONG)thread_id && current_hwnd == hwnd) { slot = i; break; }
        if (current == 0 && slot < 0) slot = i;
    }
    if (slot < 0) return FALSE;
    CbtTarget *target = &g_targets[slot];
    InterlockedExchange(&target->thread_id, 0);
    InterlockedExchangePointer((PVOID volatile *)&target->hwnd, hwnd);
    InterlockedExchangePointer((PVOID volatile *)&target->notify, notify);
    InterlockedExchange64(&target->token, (LONG64)token);
    InterlockedExchange(&target->bypass, 0);
    InterlockedExchange(&target->pending, 0);
    InterlockedExchange(&target->native_minimize, 0);
    InterlockedExchange(&target->thread_id, (LONG)thread_id);
    return TRUE;
}
__declspec(dllexport) BOOL WINAPI CbtClearTarget(DWORD thread_id, HWND hwnd) {
    for (LONG i = 0; i < CBT_TARGET_CAPACITY; ++i) {
        CbtTarget *target = &g_targets[i];
        if (InterlockedCompareExchange(&target->thread_id, 0, 0) != (LONG)thread_id) continue;
        HWND current_hwnd = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&target->hwnd, NULL, NULL);
        if (current_hwnd != hwnd) continue;
        InterlockedExchange(&target->thread_id, 0);
        InterlockedExchangePointer((PVOID volatile *)&target->hwnd, NULL);
        InterlockedExchangePointer((PVOID volatile *)&target->notify, NULL);
        InterlockedExchange64(&target->token, 0);
        InterlockedExchange(&target->bypass, 0);
        InterlockedExchange(&target->pending, 0);
        InterlockedExchange(&target->native_minimize, 0);
        return TRUE;
    }
    return FALSE;
}
__declspec(dllexport) BOOL WINAPI CbtPassNext(HWND hwnd) {
    if (!hwnd) return FALSE;
    for (LONG i = 0; i < CBT_TARGET_CAPACITY; ++i) {
        CbtTarget *target = &g_targets[i];
        if (!InterlockedCompareExchange(&target->thread_id, 0, 0)) continue;
        HWND current_hwnd = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&target->hwnd, NULL, NULL);
        if (current_hwnd == hwnd) { InterlockedExchange(&target->pending, 0); InterlockedIncrement(&target->bypass); return TRUE; }
    }
    return FALSE;
}
__declspec(dllexport) BOOL WINAPI CbtConsumeNativeMinimize(HWND hwnd) {
    if (!hwnd) return FALSE;
    for (LONG i = 0; i < CBT_TARGET_CAPACITY; ++i) {
        CbtTarget *target = &g_targets[i];
        if (!InterlockedCompareExchange(&target->thread_id, 0, 0)) continue;
        HWND current_hwnd = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&target->hwnd, NULL, NULL);
        if (current_hwnd != hwnd) continue;
        return InterlockedExchange(&target->native_minimize, 0) != 0;
    }
    return FALSE;
}
__declspec(dllexport) LRESULT CALLBACK CbtHookProc(int code, WPARAM wParam, LPARAM lParam) {
    if (code == HCBT_MINMAX && (UINT_PTR)lParam == SW_MINIMIZE) {
        HWND hwnd = (HWND)wParam;
        HWND root = GetAncestor(hwnd, GA_ROOTOWNER);
        if (!root) root = hwnd;
        DWORD thread_id = GetWindowThreadProcessId(hwnd, NULL);
        if (thread_id && root) {
            for (LONG i = 0; i < CBT_TARGET_CAPACITY; ++i) {
                CbtTarget *target = &g_targets[i];
                if (InterlockedCompareExchange(&target->thread_id, 0, 0) != (LONG)thread_id) continue;
                HWND current_hwnd = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&target->hwnd, NULL, NULL);
                if (current_hwnd != root) continue;
                // Record the native-minimize intent for the later out-of-context
                // WinEvent callback too; otherwise that callback starts the
                // ordinary minimize-to-sidebar state machine after this hook
                // has correctly allowed Windows to minimize the window.
                if (GetAsyncKeyState(VK_SHIFT) & 0x8000) {
                    InterlockedExchange(&target->native_minimize, 1);
                    break;
                }
                if (ConsumeBypass(target)) break;
                if (InterlockedCompareExchange(&target->pending, 1, 0) != 0) return 1;
                HWND notify = (HWND)InterlockedCompareExchangePointer((PVOID volatile *)&target->notify, NULL, NULL);
                ULONG_PTR token = (ULONG_PTR)InterlockedCompareExchange64(&target->token, 0, 0);
                if (notify && token && PostMessageW(notify, WM_CBT_MINIMIZE_NOTIFY, (WPARAM)root, (LPARAM)token))
                    return 1;
                InterlockedExchange(&target->pending, 0);
                break;
            }
        }
    }
    return CallNextHookEx(NULL, code, wParam, lParam);
}

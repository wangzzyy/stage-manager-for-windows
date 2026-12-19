# Temporary WH_CBT minimize blocker (diagnostic only)

**WARNING:** While this probe is installed, the selected HWND cannot be minimized by any source. This includes the title-bar button, keyboard shortcuts, system menu, and programmatic ShowWindow(SW_MINIMIZE) calls. Close the probe with Ctrl+C to restore normal behavior.

This experiment is temporary and must be removed after the feasibility test. It is not linked into Stage Manager and is not a proposed permanent DLL dependency.

## Build
The Windows CI artifact contains StageManagerCbtProbe.exe, StageManagerCbtProbe.dll, and this README in one directory.

## Test
1. Start Sysinternals DebugView and enable Capture Win32.
2. Find the target top-level HWND in the Stage Manager log. HWND values are hexadecimal; pass the value with a 0x prefix.
3. Run, for example: .\StageManagerCbtProbe.exe 0x20772
4. Try to minimize the selected window using its title-bar button.
5. Try again using a keyboard shortcut or system menu.
6. If available, trigger a programmatic ShowWindow(SW_MINIMIZE) for that HWND.
7. Confirm each attempt emits [CBT-BLOCK] and the window remains unminimized.
8. Press Ctrl+C in the probe console. Confirm the window can now be minimized normally.

The DLL installs a thread-specific WH_CBT hook. On HCBT_MINMAX, it checks for SW_MINIMIZE and the exact selected HWND, then returns 1 to prevent the operation. It does not inspect or correlate mouse input. The target HWND is shared between the injector and the injected callback through a writable shared DLL data section, avoiding synchronous IPC in the hook callback.

This test proves only that CBT can block the selected HWND's minimize transition. It does not yet integrate the block with Stage Manager's card transition, nor prove coverage for every architecture or every managed window thread.

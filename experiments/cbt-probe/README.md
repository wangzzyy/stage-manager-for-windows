# Temporary WH_CBT minimize blocker (diagnostic only)

**WARNING:** While this probe is installed, the selected HWND cannot be minimized by any source. This includes the title-bar button, keyboard shortcuts, system menu, and programmatic ShowWindow(SW_MINIMIZE) calls. Close the probe with Ctrl+C to restore normal behavior.

This experiment is temporary and must be removed after the feasibility test. It is not linked into Stage Manager and is not a proposed permanent DLL dependency.

## Build

The Windows CI artifact contains StageManagerCbtProbe.exe, StageManagerCbtProbe.dll, and this README in one directory. The current diagnostic build is x64 only; the target process must also be 64-bit for this test.

## Test

1. Start Sysinternals DebugView as Administrator and enable Capture Win32 and Capture Global Win32. Make sure its filter does not exclude messages beginning with `[CBT-`.
2. Find the target top-level HWND in the Stage Manager log. HWND values are hexadecimal; pass the value with a 0x prefix.
3. Run, for example: `.\\StageManagerCbtProbe.exe 0x20772`
4. Confirm the probe reports the expected HWND, PID, and TID.
5. Try to minimize the selected window using its title-bar button, keyboard shortcut, system menu, and (if available) a programmatic ShowWindow(SW_MINIMIZE) call.
6. Inspect DebugView for the diagnostic events described below.
7. Press Ctrl+C in the probe console. Confirm the window can now be minimized normally.

## Diagnostic events

- `[CBT-ENTER]`: the CBT callback ran. It includes the callback code, HWND, raw wParam/lParam, process/thread IDs, and the configured target HWND. It is emitted for every callback invocation, so it can be noisy.
- `[CBT-MINMAX]`: Windows delivered `HCBT_MINMAX`; the decoded command is shown.
- `[CBT-BLOCK]`: the callback matched the configured HWND and `SW_MINIMIZE`, then returned 1 to prevent the minimize transition.

Interpretation:

- No `[CBT-ENTER]` during a minimize attempt: the target thread did not invoke this callback, or DebugView did not capture its output. Check process architecture, hook installation, and DebugView capture/filter settings.
- `[CBT-ENTER]` appears but no `[CBT-MINMAX]`: the hook is running, but that action did not generate `HCBT_MINMAX` on this thread.
- `[CBT-MINMAX]` appears with a different HWND or command: inspect the values before changing the filter.
- `[CBT-BLOCK]` appears and the window stays restored: the selected transition was intercepted successfully.

The DLL installs a thread-specific WH_CBT hook. On `HCBT_MINMAX`, it checks for `SW_MINIMIZE` and the exact selected HWND, then returns 1 to prevent the operation. It does not inspect or correlate mouse input. The target HWND is shared between the injector and the injected callback through a writable shared DLL data section, avoiding synchronous IPC in the hook callback.

This test proves only that CBT can block the selected HWND's minimize transition. It does not yet integrate the block with Stage Manager's card transition, nor prove coverage for every architecture or every managed window thread.

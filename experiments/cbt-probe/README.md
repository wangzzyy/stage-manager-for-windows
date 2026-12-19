# Temporary WH_CBT probe (diagnostic only)

This experiment is temporary and must be removed after the CBT feasibility test. It does not block or alter minimize operations.

## Build
The Windows CI artifact contains StageManagerCbtProbe.exe, StageManagerCbtProbe.dll, and this README in one directory. To build locally, run .\build.ps1 in PowerShell with Visual C++ Build Tools installed.

## Observe
1. Start Sysinternals DebugView and enable Capture Win32.
2. Find the target top-level HWND in the Stage Manager log. HWND values are hexadecimal; pass the value with a 0x prefix.
3. Run, for example: .\StageManagerCbtProbe.exe 0x20772
4. Reproduce one minimize-button click. Do not use keyboard shortcuts during this first test.
5. Save the [CBT-PROBE] lines from DebugView.
6. Press Ctrl+C in the probe console to uninstall.

The hook is thread-specific to the selected HWND's owning thread. It observes HCBT_SYSCOMMAND when the command is SC_MINIMIZE and HCBT_MINMAX with the target HWND and show command. It never blocks; all events are passed to CallNextHookEx.

Compare event tick/cursor with Stage Manager low-level mouse-hook logs. Then separately test a keyboard-triggered minimize and, if possible, a programmatic minimize. This probe only observes; it does not infer origin or block anything.

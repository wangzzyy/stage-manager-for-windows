# Game Fullscreen Sidebar Suppression

## Goal

Hide a display's Stage Manager sidebar only while its foreground application is
a game running in exclusive fullscreen or borderless fullscreen mode. Windowed
games and ordinary fullscreen video playback must not suppress the sidebar.

This document records the implementation design before enabling the behavior.
It intentionally does not change runtime behavior.

## Detection strategy

Use a conjunction of independent signals rather than executable-name lists:

1. **Foreground process engine fingerprint**
   - Inspect the foreground window's process modules.
   - Recognize known runtime modules for Unity, Unreal Engine, Godot, and
     CryEngine (for example, `UnityPlayer.dll`, Unreal runtime modules,
     Godot runtime modules, and CryEngine modules).
   - Treat a match as evidence, not proof: non-game applications can embed
     these engines, and custom/static builds may expose no recognizable module.
   - Cache results by PID and process creation identity; do not enumerate
     modules on every pointer-poll tick.
   - If module inspection is denied (for example, integrity-level mismatch),
     return "unknown" and leave the sidebar behavior unchanged.

2. **Fullscreen geometry**
   - Require the foreground top-level window to cover the full bounds of one
     monitor, not merely its work area or a maximized work-area rectangle.
   - Use the DWM frame bounds and monitor bounds with a small DPI-aware
     tolerance.
   - This catches borderless fullscreen. It does not by itself distinguish a
     fullscreen video from a game.

3. **Exclusive fullscreen signal**
   - Keep the existing `ABN_FULLSCREENAPP` handling for z-order.
   - It may be used as supporting evidence for exclusive fullscreen, but must
     not independently trigger game suppression: Windows reports fullscreen
     applications, not specifically games.

A game suppression decision should require a recognized engine fingerprint
and fullscreen geometry, or a separately validated exclusive-fullscreen signal
paired with a recognized engine fingerprint. Unknown or ambiguous cases should
fail open (keep the sidebar available).

## Sidebar behavior

- Track suppression per monitor, because a game can be fullscreen on one
  display while other displays remain in normal use.
- When suppression starts, hide both the strip HWND and its thumbnail-overlay
  HWND, and prevent edge-reveal polling from showing them again.
- In Fixed mode, release the AppBar reservation while suppressed and reserve
  it again when suppression ends, so the desktop does not retain an empty
  sidebar-width gap.
- Restore the normal visibility, AppBar reservation, and z-order policy when
  the game leaves fullscreen, loses foreground, exits, or cannot be confirmed.
- Do not park, resize, or otherwise manage the game window as part of detection.

## Video false-positive handling

There is no universal Windows API that reports "this window is playing video".
Therefore engine detection is a heuristic, not a perfect game/video classifier.
The safest policy is to:
- avoid classifying fullscreen geometry alone as a game;
- require a known engine fingerprint;
- fail open when process/module inspection is unavailable;
- add an explicit user override only if real-world testing shows it is needed.

An application built with Unity or Unreal for video playback can still match the
engine fingerprint. That limitation should be documented rather than hidden.

## Performance and safety

- Trigger inspection on foreground changes and relevant window-state/geometry
  events; use a bounded cache for process fingerprints.
- Keep Win32 process/module access in the existing `internal/winapi` layer.
- Do not inject into, hook, or modify the game process.
- Avoid requiring administrator privileges. If access is denied, do not hide
  the sidebar.
- Preserve current `ABN_FULLSCREENAPP` z-order behavior independently.

## Validation matrix

| Scenario | Expected result |
| --- | --- |
| Unity windowed game | Sidebar remains visible |
| Unity borderless fullscreen game | Sidebar hidden on that monitor |
| Unreal exclusive fullscreen game | Sidebar hidden on that monitor |
| Godot borderless fullscreen game | Sidebar hidden on that monitor |
| Browser fullscreen video | Sidebar remains visible |
| Ordinary video player fullscreen | Sidebar remains visible |
| Maximized productivity app | Sidebar remains visible |
| Engine module inaccessible | Sidebar remains visible |
| Fullscreen engine-based non-game app | Known heuristic limitation; test and document |

## Implementation sequence

1. Add unit-tested engine-module fingerprint matching and process-module
   enumeration in `internal/winapi`.
2. Add monitor-aware fullscreen geometry classification.
3. Add per-display suppression state and reversible strip/AppBar lifecycle.
4. Add debug logging and tests for state transitions, cache expiry, and
   fail-open behavior.
5. Run Windows build/tests and manually validate the matrix above before
   enabling the feature by default.

# DWM Thumbnail Lab (Windows-only)

An isolated experiment for the Alt+Tab / DWM thumbnail research. It creates two windows owned by this process: a destination window and a source window that paints a changing GDI frame counter every 100 ms.

It never enumerates or modifies other applications' windows, never moves the source window, does not use WGC, and does not periodically call DwmUpdateThumbnailProperties. The thumbnail relationship and properties are set once after registration.

## Run

From `stage_mgr_go` on Windows:

```powershell
go run ./cmd/dwmthumb-lab
```

Focus the Lab window before using these keys:

| Key | Test |
|---|---|
| `1` | Restore source; clear cloak and freeze |
| `2` | Hide source with SW_HIDE |
| `3` | Minimize source |
| `4` | Toggle DWMWA_CLOAK |
| `5` | Set DWMWA_FREEZE_REPRESENTATION=TRUE |
| `6` | Set DWMWA_FREEZE_REPRESENTATION=FALSE |
| `Esc` | Quit |

For the occlusion case, manually place another window over the source. Do not move the source window.

## Observe

Compare the source frame counter and the DWM thumbnail side by side. Record whether the thumbnail keeps changing while visible or covered, what happens after hide/minimize/cloak/freeze, and whether pressing `1` resumes updates.

If the counter itself stops in the source window, that is not evidence about DWM thumbnail transport.

## Limits

- This first harness tests GDI repaint only, not DirectComposition / DirectX.
- The off-screen-position test is intentionally omitted to respect the project constraint not to move windows.
- Run on the affected Windows 10/11 build and record the exact OS build.
- Diagnostic only; it does not alter Stage Manager's thumbnail code.

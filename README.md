<p align="center">
  <img src="stage_mgr_go/resources/icon.png" width="128" height="128" alt="Stage Manager for Windows icon">
</p>

<h1 align="center">Stage Manager for Windows</h1>

<p align="center">
  macOS Stage Manager, on Windows.
</p>

<p align="center">
  <a href="README.zh-CN.md">简体中文</a> · <strong>English</strong>
</p>

<p align="center">
  <a href="https://github.com/e1roy/stage-manager-for-windows/releases"><img src="https://img.shields.io/github/v/release/e1roy/stage-manager-for-windows" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/e1roy/stage-manager-for-windows" alt="MIT License"></a>
  <img src="https://img.shields.io/badge/platform-Windows%2010%2F11-0078D4" alt="Windows 10/11">
</p>

<p align="center">
  <a href="https://github.com/user-attachments/assets/d7c72abf-a951-44b9-9254-7b855a17b556">▶ Demo video</a>
</p>


<p align="center">
  <img src="docs/screenshot.png" width="100%" alt="One app in the middle of the screen, the rest tucked away on the left">
</p>

## What it does

Only the app you're using stays on the desktop. Everything else shrinks into cards along the screen edge, left or right as set for each display. Click a card to switch to it.

## Features

- One stage and one strip per monitor: only the app you're using stays on the desktop.
- The rest are grouped by app into cards, on the left or the right edge.
- Click a card to switch; Alt+Tab and the taskbar work as usual. Clicking the wallpaper clears the stage (Settings → Stage, on by default).
- With inactive windows hidden, minimizing a staged window normally minimizes it to the taskbar; if no other window remains on the stage, the previous stage comes back. Turn on “Minimize sends the stage to the sidebar” to send the whole stage group to the strip and bring back the previous stage instead. Win+D and Win+M clear all managed stages into their strips; repeating the shortcut does not restore them. Disabling inactive-window hiding restores native shortcuts.
- Drag a card to the desktop, or Shift-click it, to put two apps on the stage; windows are not tiled or resized, and each keeps its own position.
- The card of the stage you just left gets a dashed outline in the accent color, so after a detour to another app you can see at a glance what you were in the middle of. It can be turned off in Settings → Strip.
- Cards that stay put: turn on "List every stage in the strip" (Settings → Strip, off by default) and the cards stop trading places as you switch. The app on the stage keeps its card in the strip, as a faint gray ghost with a green check on its corner, whose opacity and grayscale you can set, and moving the pointer onto it, or a click, shakes it to say that this is the one open; the app you leave goes back to its own slot rather than the one you clicked, and new apps join at the bottom. If that slot is out of sight, the strip scrolls to it.
- List of the stage's windows: when the stage holds more than one window, small live thumbnails of them are listed top to bottom at the top of the strip, numbered 1/N, the active one highlighted, each tile tinted with the main color its window shows (black, white and gray left out), so windows of one app, such as VS Code windows with different title bar colors, tell apart at a glance. Click one to bring it to the front, hover to close it, or right-click to send its app to the strip. It can be turned off in Settings → Strip.
- Overview of every window on a display: click one to switch, hover for its close button, or press Escape. Win+Tab opens it on every display at once, as Task View does. A button over the bottom-left corner is available only where a centered Windows 11 taskbar leaves that corner free. With the strip on the left, that button and the panel at the bottom of the strip join into one big rounded button, flush with the screen's left and bottom edges, that lights up as one. The panel is frosted glass: its opacity and background blur are adjustable.
- Drag a window to another monitor and it joins the stage there; drop a window into a visible strip to send its app there.
- Drag a card up or down to reorder the strip, or into another monitor's strip to move the app there without opening it. Overlap the center of another card for half a second, then let go to combine the two app groups.
- Fixed or floating is a global strip mode; left/right placement and on/off are set per display. Width, icon size, spacing, card position and tilt are adjustable; cards can sit lower than the middle, nearer to hand.
- Right-click a card to switch to it, join the stage, split a group (the stage's own card too), close its windows, always exclude its app, or exclude its windows for the current run only.
- Keep windows of selected apps together even when separate-window mode is on (File Explorer by default). Add or remove an app from a card's right-click menu, or manage the list under Settings → Stage.
- Companions: tools you open beside an app (such as a commit dialog) join the stage instead of taking it. TortoiseSVN and TortoiseGit commit tools are included by default; manage the list in Settings.
- Nothing gets lost: off-stage windows are parked just outside the desktop and journaled. Quitting or signing out puts them back; after a crash, the next start restores them from the journal, and the watchdog does so if the UI thread stops responding. A taskbar thumbnail peek brings one home for a moment, and the tray menu can recover off-screen windows.
- Packaged apps such as Calculator and Photos use the icon shown by Start and the taskbar.
- Interface in Simplified Chinese, Traditional Chinese, English and Japanese.

## Install

Grab the installer from [Releases](https://github.com/e1roy/stage-manager-for-windows/releases/latest) and run it. No admin rights needed.

> [!NOTE]
> The installer isn't signed, so Windows may warn about an unknown publisher. Click "Run anyway".

Works on Windows 10 and 11 (64-bit).

## How to use

- **Switch apps**: click a card on the left, or use Alt+Tab and the taskbar as usual.
- **See every window**: Win+Tab, or the panel at the bottom of the strip. Click one to switch to it; hover for its close button, or press Escape to close the overview.
- **See the stage's windows**: the numbered thumbnails at the top of the strip list every window on the stage. Click one to bring it forward, hover to close it, right-click to send its app to the strip.
- **Close an app from the strip**: hover a card and click the round × at its top right; a card of several apps closes all of their windows.
- **Two apps at once**: drag a card onto the desktop, or Shift-click it. Windows keep their own positions; Stage Manager does not tile or resize them.
- **Settings**: left-click the tray icon. Fixed/Floating is a global choice; left/right placement and on/off are per display. Floating hides when covered and returns when the pointer reaches that edge, except within 80 DIPs of the top or bottom. Adjust width, icon size, spacing, card position, tilt, flight speed and quality, language and launch at login. The pages are listed down the left of the window (General, Sidebar, Stage, All Windows, Exceptions, Excluded, About); everything about the overview (Win+Tab, the panel at the bottom of the strip, the corner button, the highlight color) is under All Windows. Manage permanently excluded apps under Excluded.
- **Combine groups**: overlap the center of another card for half a second, then release to add its apps to the target group. The dragged card disappears.
- **Split a group**: right-click its card.
- **Tray menu**: Recover off-screen windows, Settings, Restart and Quit. Restart and Quit put every window back first; Restart then starts Stage Manager again. `StageManagerForWindows.exe --quit` does the same for a running instance.
- **Updates**: 10 seconds after launch, then every 6 hours, Stage Manager reads the one-line `.version` file on GitHub's `main` branch. It only notifies; it never downloads or installs. Settings → About shows the local and latest versions, with Check now and Download. When a newer one is out, a red dot appears on the tray icon and on Settings → About; click "Download" there, or the first item of the tray menu, to open the release page. Turn it off in Settings → About.

## Known issues

- Cards show a snapshot from the moment the window was tucked away; they don't update live.
- Some games and DRM-protected video can't be captured, so their card shows only the icon.
- Apps running as administrator may not be manageable.

## Build it yourself

Requires Go 1.27.3 or newer:

```powershell
git clone git@github.com:e1roy/stage-manager-for-windows.git
cd stage-manager-for-windows\stage_mgr_go
go run .
```

See [stage_mgr_go/README.md](stage_mgr_go/README.md) for building and running it safely, and [docs/CODEMAP.md](docs/CODEMAP.md) for where each behavior lives. [Issues](https://github.com/e1roy/stage-manager-for-windows/issues) and PRs welcome.

## Other

No data collection. The only network access is checking GitHub for new releases, which you can turn off. [MIT License](LICENSE).

## Acknowledgements

This project is forked from [renkai9418/stage-bar](https://github.com/renkai9418/stage-bar). Thanks to [@renkai9418](https://github.com/renkai9418) for the original work.

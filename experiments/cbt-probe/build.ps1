$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$dist = Join-Path $root "dist"
if (Test-Path $dist) { Remove-Item $dist -Recurse -Force }
New-Item -ItemType Directory -Path $dist | Out-Null
$programFilesX86 = [Environment]::GetFolderPath('ProgramFilesX86')
$vswhere = Join-Path $programFilesX86 "Microsoft Visual Studio\Installer\vswhere.exe"
if (-not (Test-Path $vswhere)) { throw "vswhere.exe not found; Visual C++ Build Tools are required." }
$vs = & $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (-not $vs) { throw "Visual C++ x64 tools not found." }
$devcmd = Join-Path $vs "Common7\Tools\VsDevCmd.bat"
if (-not (Test-Path $devcmd)) { throw "VsDevCmd.bat not found." }
$cmd = 'call "' + $devcmd + '" -arch=amd64 && cd /d "' + $root + '" && cl /nologo /W4 /O2 /LD cbtprobe.c /link /OUT:"' + (Join-Path $dist "StageManagerCbtProbe.dll") + '" user32.lib && cl /nologo /W4 /O2 host.c /link /OUT:"' + (Join-Path $dist "StageManagerCbtProbe.exe") + '" user32.lib'
& cmd.exe /d /s /c $cmd
if ($LASTEXITCODE -ne 0) { throw "CBT probe compilation failed: $LASTEXITCODE" }
Copy-Item (Join-Path $root "README.md") $dist

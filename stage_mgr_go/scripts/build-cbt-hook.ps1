$ErrorActionPreference = "Stop"
$vswhere = Join-Path ${env:ProgramFiles(x86)} "Microsoft Visual Studio\Installer\vswhere.exe"
if (-not (Test-Path $vswhere)) { throw "vswhere.exe not found: $vswhere" }
$vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (-not $vs) { throw "Visual Studio C++ x64 build tools were not found." }
$vcvars = Join-Path $vs "VC\Auxiliary\Build\vcvars64.bat"
if (-not (Test-Path $vcvars)) { throw "vcvars64.bat not found: $vcvars" }
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root "internal\winapi"
$source = Join-Path $PSScriptRoot "cbt_hook.c"
New-Item -ItemType Directory -Force -Path $out | Out-Null
$dll = Join-Path $out "cbt_hook.dll"
$obj = Join-Path $out "cbt_hook.obj"
$lib = Join-Path $out "cbt_hook.lib"
$command = 'call "{0}" >nul && cl.exe /nologo /LD /O2 /MT /W4 /Fo"{1}" /Fe:"{2}" "{3}" user32.lib /link /IMPLIB:"{4}"' -f $vcvars, $obj, $dll, $source, $lib
& $env:ComSpec /d /s /c $command
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $dll)) { throw "MSVC failed to build the embedded CBT hook DLL (exit $LASTEXITCODE)." }
Write-Host "Built embedded CBT hook: $dll"

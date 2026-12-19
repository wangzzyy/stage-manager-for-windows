param(
    [Parameter(Mandatory = $true)]
    [string] $OutputDirectory
)

$ErrorActionPreference = "Stop"

$vswhere = Join-Path ${env:ProgramFiles(x86)} "Microsoft Visual Studio\\Installer\\vswhere.exe"
if (-not (Test-Path $vswhere)) {
    throw "vswhere.exe not found: $vswhere"
}

$vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (-not $vs) {
    throw "Visual Studio C++ x64 build tools were not found."
}

$vcvars = Join-Path $vs "VC\\Auxiliary\\Build\\vcvars64.bat"
if (-not (Test-Path $vcvars)) {
    throw "vcvars64.bat not found: $vcvars"
}

New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$out = [IO.Path]::GetFullPath($OutputDirectory)
$source = $PSScriptRoot

# Compile the probe DLL and its tiny console injector with the same x64 toolchain.
# Keep all outputs outside the repository and outside the normal app package.
$commands = @(
    'call "{0}" >nul && cl.exe /nologo /LD /O2 /W4 /D_CRT_SECURE_NO_WARNINGS /Fo"{1}\\cbtprobe.obj" /Fe:"{1}\\StageManagerCbtProbe.dll" "{2}\\cbtprobe.c" user32.lib' -f $vcvars, $out, $source
    'cl.exe /nologo /O2 /W4 /D_CRT_SECURE_NO_WARNINGS /Fo"{0}\\host.obj" /Fe:"{0}\\StageManagerCbtProbe.exe" "{1}\\host.c" user32.lib' -f $out, $source
)
$command = $commands -join " && "
& $env:ComSpec /d /s /c $command
if ($LASTEXITCODE -ne 0) {
    throw "MSVC compilation failed with exit code $LASTEXITCODE."
}

Get-ChildItem $out | Format-Table Name, Length

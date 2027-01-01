param(
    [string]$OutDir = "dist",
    [switch]$Linux
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

function Find-GoExe {
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }

    $searchRoots = @()
    if ($env:OPENWATCH_DIR) { $searchRoots += $env:OPENWATCH_DIR }
    $parent = Split-Path -Parent $root
    if ($parent) {
        $searchRoots += (Get-ChildItem -Path $parent -Directory -Filter "OpenWatch*" -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName })
    }
    foreach ($dir in $searchRoots) {
        $cur = Join-Path $dir ".toolchain\current.txt"
        if (Test-Path $cur) {
            $ver = (Get-Content $cur).Trim()
            $cand = Join-Path $dir ".toolchain\$ver\go\bin\go.exe"
            if (Test-Path $cand) { return $cand }
        }
    }
    throw "Go executable not found on PATH (install Go 1.24+ or set OPENWATCH_DIR to an OpenWatch directory with .toolchain)."
}

$goExe = Find-GoExe
Write-Host "Using Go: $goExe"
& $goExe version

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$bins = @("ow-master", "ow-announcer", "ow-sync", "ow-gui", "ow-browser")

$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
foreach ($b in $bins) {
    $out = Join-Path $OutDir "$b.exe"
    Write-Host "Building $out (windows/amd64)..."
    & $goExe build -trimpath -ldflags="-s -w" -o $out "./cmd/$b"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

if ($Linux) {
    $linuxDir = Join-Path $OutDir "linux-amd64"
    New-Item -ItemType Directory -Force -Path $linuxDir | Out-Null
    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    foreach ($b in $bins) {
        $out = Join-Path $linuxDir $b
        Write-Host "Building $out (linux/amd64)..."
        & $goExe build -trimpath -ldflags="-s -w" -o $out "./cmd/$b"
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    }
}

Write-Host "Build complete -> $OutDir"

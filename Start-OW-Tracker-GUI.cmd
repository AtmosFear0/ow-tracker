@echo off
cd /d "%~dp0"
if not exist "dist\ow-gui.exe" (
  echo [OW-Tracker] dist\ow-gui.exe not found, building first...
  powershell -NoProfile -ExecutionPolicy Bypass -File build.ps1
)
"dist\ow-gui.exe" %*

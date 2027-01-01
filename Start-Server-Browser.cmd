@echo off
cd /d "%~dp0"
if exist "ow-browser.exe" (
  "ow-browser.exe" %*
  exit /b %ERRORLEVEL%
)
if not exist "dist\ow-browser.exe" (
  echo [OW-Tracker] dist\ow-browser.exe not found, building first...
  powershell -NoProfile -ExecutionPolicy Bypass -File build.ps1
)
"dist\ow-browser.exe" %*

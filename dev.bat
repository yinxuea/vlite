@echo off
setlocal
cd /d "%~dp0"

where go >nul 2>nul
if errorlevel 1 (
  echo [vlite] Go not found. Install Go 1.27.3 and add it to PATH.
  pause
  exit /b 1
)

echo [vlite] Dev hot-reload mode. Editing source rebuilds and restarts the app.
echo [vlite] Close the app window to stop.
go run -tags dev ./cmd/vlite-go

set code=%errorlevel%
if not "%code%"=="0" (
  echo [vlite] Exited with code %code%.
  pause
)
exit /b %code%

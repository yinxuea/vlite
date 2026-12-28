@echo off
rem Restart helper for tools\dev.bat: close the app, rebuild, start it again.
rem The kill must come first - Windows will not let the linker overwrite
rem target\debug\vlite.exe while it is running, and a failed link leaves the
rem old binary in place (the classic "my change did nothing" symptom).
rem Pure ASCII + CRLF: non-ASCII comments break cmd parsing (AGENTS.md R9).
setlocal
cd /d "%~dp0.."

taskkill /F /IM vlite.exe >nul 2>nul
cargo build
if errorlevel 1 (
    echo.
    echo [dev] build failed - fix the errors above, no window was started.
    exit /b 1
)
rem "start" instead of a plain call: the shell command must return immediately,
rem otherwise cargo-watch cannot start the next build while the app is open.
start "" "target\debug\vlite.exe"
exit /b 0

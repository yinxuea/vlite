@echo off
rem Dev loop: rebuild and restart on save.
rem Theme tweaks: edit themes\override.json, no restart needed.
rem
rem DO NOT use "cargo watch -x run": it holds the cargo build lock for the whole
rem lifetime of the app, so cargo test / clippy / check.bat all fail with
rem "failed to open target\debug\.cargo-build-lock".
rem
rem DO NOT put the build in "-x build" either. cargo-watch runs the build first
rem and the -s command afterwards, so the previous vlite.exe is still running
rem while the linker tries to write target\debug\vlite.exe. Windows keeps a
rem running image locked, so linking fails and the -s command just restarts the
rem OLD binary: saving a file looks like "hot reload did nothing" and the
rem console fills with "os error 5" lock warnings.
rem Everything (kill -> build -> run) therefore lives in tools\relaunch.bat,
rem so the exe is closed BEFORE cargo touches it.
setlocal
cd /d "%~dp0.."

where cargo-watch >nul 2>nul
if errorlevel 1 (
    echo cargo-watch not found. Install it with: cargo install cargo-watch
    exit /b 1
)

echo Watching src\ and crates\. Save to rebuild + restart. Ctrl-C to quit.
echo.
cargo watch -w src -w crates -s "tools\relaunch.bat"

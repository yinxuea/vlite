@echo off
rem Full pre-commit gate: fmt + clippy(feature matrix) + audit + test(feature matrix).
rem See docs/CODE-STYLE.md section 8.
setlocal
cd /d "%~dp0.."

echo [1/4] cargo fmt
cargo fmt
if errorlevel 1 goto fail

echo [2/4] clippy: default / no-default-features / all-features
cargo clippy --workspace --all-targets -- -D warnings
if errorlevel 1 goto fail
cargo clippy --workspace --all-targets --no-default-features -- -D warnings
if errorlevel 1 goto fail
cargo clippy --workspace --all-targets --all-features -- -D warnings
if errorlevel 1 goto fail

echo [3/4] python tools\audit.py
python tools\audit.py
if errorlevel 1 goto fail

echo [4/4] cargo test: default / no-default-features / all-features
cargo test --workspace
if errorlevel 1 goto fail
cargo test --workspace --no-default-features
if errorlevel 1 goto fail
cargo test --workspace --all-features
if errorlevel 1 goto fail

echo.
echo All checks passed.
exit /b 0

:fail
echo.
echo Failed. See output above.
exit /b 1

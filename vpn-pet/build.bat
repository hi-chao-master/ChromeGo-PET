@echo off
setlocal EnableExtensions

rem Build ChromeGo VPN desktop pet into ChromeGo-VPN.exe (one directory above vpn-pet).
rem Must pass "." to go build so that rsrc_windows_amd64.syso (embedded icon) is linked.
rem Pure ASCII script on purpose: never affected by cmd.exe codepage (GBK/UTF-8).

cd /d "%~dp0"
title Build ChromeGo-VPN.exe

if "%OUT%"=="" set "OUT=%~dp0..\ChromeGo-VPN.exe"

echo ============================================
echo   ChromeGo VPN Pet - Build Script
echo ============================================
echo Source dir : %~dp0
echo Output exe : %OUT%
echo.

where go >nul 2>&1
if errorlevel 1 (
    echo [ERROR] Go is not installed or not in PATH.
    echo Download Go from https://go.dev/dl/ and install it first.
    echo.
    pause
    exit /b 1
)

if not exist "go.mod" (
    echo [ERROR] go.mod not found in %~dp0
    echo Put this script inside the vpn-pet folder together with main.go and go.mod.
    echo.
    pause
    exit /b 1
)

if not exist "rsrc_windows_amd64.syso" (
    echo [WARN] rsrc_windows_amd64.syso not found. The exe will build without the embedded icon.
    echo.
)

echo Building...
go build -trimpath -ldflags "-s -w -H=windowsgui" -o "%OUT%" .
if errorlevel 1 (
    echo.
    echo [ERROR] Build failed.
    echo If the error says "Access is denied" or "The process cannot access the file",
    echo ChromeGo-VPN.exe is currently running. Close it first, then run this script again.
    echo.
    pause
    exit /b 1
)

echo.
echo [OK] Build succeeded: %OUT%
echo Note: runtime images are loaded from vpn-pet\imgs\ relative to the exe.
echo       Keep the vpn-pet\imgs folder next to ChromeGo-VPN.exe.
echo.
pause

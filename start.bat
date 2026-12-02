@echo off
chcp 65001 >nul 2>&1
setlocal enabledelayedexpansion
cd /d "%~dp0"
if not exist "artex.exe" (
    echo [artex] Не найден artex.exe. Распакуйте ZIP полностью.
    pause
    exit /b 1
)
if /i "%~1"=="-h" goto help
if /i "%~1"=="-help" goto help
if /i "%~1"=="--help" goto help
if not exist "setup.exe" (
    echo [artex] Не найден setup.exe. Распакуйте ZIP полностью.
    pause
    exit /b 1
)
"setup.exe"
if errorlevel 1 (
    pause
    exit /b 1
)
echo [artex] Откройте http://127.0.0.1:8787 в браузере после запуска сервера.
echo [artex] Для остановки нажмите Ctrl+C в этом окне.
set /a delay=1
:loop
"artex.exe" -addr 127.0.0.1:8787 %*
set "code=!ERRORLEVEL!"
if "!code!"=="0" exit /b 0
if "!code!"=="75" (
    set /a delay=1
    goto loop
)
echo [artex] Ошибка выхода ^(код !code!^). Повтор через !delay! сек.
set /a pings=!delay!+1
ping -n !pings! 127.0.0.1 >nul 2>&1
set /a delay=!delay!*2
if !delay! gtr 60 set /a delay=60
goto loop
:help
"artex.exe" -h
exit /b %ERRORLEVEL%

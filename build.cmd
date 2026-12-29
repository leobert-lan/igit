@echo off
setlocal EnableExtensions EnableDelayedExpansion
chcp 65001 >nul 2>nul

rem igit Windows 编译打包脚本：支持双击运行或命令行调用（可传 --no-pause 跳过暂停）
cd /d "%~dp0"

set "NO_PAUSE=0"
for %%A in (%*) do (
    if /i "%%~A"=="--no-pause" set "NO_PAUSE=1"
    if /i "%%~A"=="-q" set "NO_PAUSE=1"
)

where go >nul 2>nul
if errorlevel 1 (
    echo [x] 没找到 go，请确认 Go 已安装并在 PATH 中
    echo     https://go.dev/dl/
    goto :fail
)

set "CGO_ENABLED=0"
set "GOOS=windows"
if not defined GOARCH (
    for /f "usebackq delims=" %%A in (`go env GOARCH`) do set "GOARCH=%%A"
)
if not defined GOARCH set "GOARCH=amd64"

set "VERSION=0.2.0"
where git >nul 2>nul
if not errorlevel 1 (
    for /f "usebackq delims=" %%V in (`git describe --tags --always --dirty 2^>nul`) do (
        if not "%%V"=="" set "VERSION=%%V"
    )
)

for /f "usebackq delims=" %%G in (`go version`) do set "GO_VER=%%G"
echo [*] Go 版本: !GO_VER!
echo [*] 目标平台: !GOOS!/!GOARCH! (CGO_ENABLED=0)
echo [*] 构建版本: !VERSION!

rem 编译或复用 Windows 图标与版本资源 (.syso)
set "RSRC_OUT=rsrc_windows_!GOARCH!.syso"
if exist "assets\igit.rc" if exist "assets\igit.ico" (
    where windres >nul 2>nul
    if not errorlevel 1 (
        set "WINDRES_FMT="
        if /i "!GOARCH!"=="amd64" set "WINDRES_FMT=-F pe-x86-64"
        if /i "!GOARCH!"=="386" set "WINDRES_FMT=-F pe-i386"
        windres -i assets\igit.rc -o "!RSRC_OUT!" -O coff !WINDRES_FMT! --include-dir=assets
        if errorlevel 1 (
            echo [!] windres 生成图标资源失败，将继续使用已有资源文件
        ) else (
            echo [*] 已更新 Windows 图标资源: !RSRC_OUT!
        )
    ) else (
        if exist "!RSRC_OUT!" (
            echo [*] 使用预编译图标资源: !RSRC_OUT!
        ) else (
            echo [!] 未找到 windres 且缺少 !RSRC_OUT!，本次产物将不含 EXE 图标
        )
    )
)

rem 先编译到临时文件，支持 igit.exe 正在运行时通过重命名平滑替换
set "TMP_BIN=igit.exe~"
if exist "!TMP_BIN!" del /f /q "!TMP_BIN!" >nul 2>nul

go build -trimpath -ldflags="-s -w -X main.version=!VERSION!" -o "!TMP_BIN!" .
if errorlevel 1 (
    if exist "!TMP_BIN!" del /f /q "!TMP_BIN!" >nul 2>nul
    echo.
    echo [x] 编译失败
    goto :fail
)

if exist "igit.prev.exe" del /f /q "igit.prev.exe" >nul 2>nul
if exist "igit.exe" (
    move /y "igit.exe" "igit.prev.exe" >nul 2>nul
    if errorlevel 1 (
        echo [x] 无法替换 igit.exe，请关闭占用的进程后重试
        if exist "!TMP_BIN!" del /f /q "!TMP_BIN!" >nul 2>nul
        goto :fail
    )
)

move /y "!TMP_BIN!" "igit.exe" >nul 2>nul
if errorlevel 1 (
    if exist "igit.prev.exe" move /y "igit.prev.exe" "igit.exe" >nul 2>nul
    echo [x] 写入 igit.exe 失败
    goto :fail
)

if exist "igit.prev.exe" del /f /q "igit.prev.exe" >nul 2>nul

echo.
echo [ok] 已生成 %CD%\igit.exe
for %%F in (igit.exe) do echo      大小: %%~zF bytes
echo.
goto :done

:fail
call :maybe_pause
exit /b 1

:done
call :maybe_pause
exit /b 0

:maybe_pause
if "!NO_PAUSE!"=="1" exit /b 0
echo !CMDCMDLINE! | findstr /i /c:"/c" >nul 2>nul
if not errorlevel 1 pause
exit /b 0

@echo off
chcp 65001 >nul
setlocal EnableExtensions DisableDelayedExpansion
cd /d "%~dp0" || exit /b 1

set "ROOT=%~dp0"
set "SERVER=%ROOT%server"
set "WEB=%ROOT%web"
set "OUT=%ROOT%build"
if defined BUILD_OUT (
    for %%I in ("%BUILD_OUT%") do set "OUT=%%~fI"
)

set "SKIPWEB="
set "PACK_ATTEMPTED="
if /i "%~1"=="skipweb" (
    set "SKIPWEB=1"
    if not "%~2"=="" (
        echo [错误] 用法：build.bat [skipweb]；入口请在 web\.env.production 中配置。
        goto :fail
    )
) else (
    if not "%~1"=="" (
        echo [错误] 用法：build.bat [skipweb]；入口请在 web\.env.production 中配置。
        goto :fail
    )
)
if not exist "%SERVER%\main.go" (
    echo [错误] 找不到服务端入口：%SERVER%\main.go
    goto :fail
)
if not exist "%WEB%\package.json" (
    echo [错误] 找不到前端项目：%WEB%\package.json
    goto :fail
)
if not exist "%WEB%\.env.production" (
    echo [错误] 找不到生产环境文件：%WEB%\.env.production
    goto :fail
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%ROOT%deploy\pack_config.ps1" -FrontendEnvPath "%WEB%\.env.production" -ValidateOnly
if errorlevel 1 goto :fail
if not exist "%SERVER%\config\config.example.yaml" (
    echo [错误] 找不到服务端示例配置。
    goto :fail
)

echo 前端基路径和后端管理 API 前缀均由 web\.env.production 配置。
echo.
echo [1/4] 构建前端（生产模式压缩）
if defined SKIPWEB (
    echo    跳过前端构建，复用 web\dist。
) else (
    call :build_frontend
    if errorlevel 1 goto :fail
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%ROOT%deploy\pack_config.ps1" -FrontendEnvPath "%WEB%\.env.production" -FrontendDistPath "%WEB%\dist" -ValidateOnly
if errorlevel 1 goto :fail

REM 拒绝过期的前端产物时保留上一次打包输出。
if exist "%OUT%" (
    echo 清空旧打包目录：%OUT%
    rd /s /q "%OUT%"
    if exist "%OUT%" (
        echo [错误] 无法清空 build 目录，请检查文件占用或权限。
        goto :fail
    )
)
mkdir "%OUT%"
if errorlevel 1 goto :fail

REM 这是构建时生成的 GoFrame 前端资源注册代码，清除上次中断留下的文件。
if exist "%SERVER%\internal\packed\packed.go" (
    del /q "%SERVER%\internal\packed\packed.go" >nul 2>&1
    if exist "%SERVER%\internal\packed\packed.go" (
        echo [错误] 无法清理上次生成的前端资源注册文件。
        goto :fail
    )
)

echo.
echo [2/4] 准备运行配置和日志目录
xcopy "%SERVER%\config" "%OUT%\config\" /E /I /Y /Q >nul
if errorlevel 1 goto :fail
if not exist "%OUT%\config\config.yaml" (
    copy /y "%OUT%\config\config.example.yaml" "%OUT%\config\config.yaml" >nul
    if errorlevel 1 goto :fail
)
if exist "%OUT%\config\storage\cache" (
    rd /s /q "%OUT%\config\storage\cache"
    if errorlevel 1 goto :fail
)
if exist "%OUT%\config\storage\diskqueue" (
    rd /s /q "%OUT%\config\storage\diskqueue"
    if errorlevel 1 goto :fail
)
if not exist "%OUT%\config\storage\cache" mkdir "%OUT%\config\storage\cache"
if errorlevel 1 goto :fail
if not exist "%OUT%\config\storage\diskqueue" mkdir "%OUT%\config\storage\diskqueue"
if errorlevel 1 goto :fail
if not exist "%OUT%\logs" mkdir "%OUT%\logs"
if errorlevel 1 goto :fail
powershell -NoProfile -ExecutionPolicy Bypass -File "%ROOT%deploy\pack_config.ps1" -Path "%OUT%\config\config.yaml" -FrontendEnvPath "%WEB%\.env.production"
if errorlevel 1 goto :fail

echo.
echo [3/4] 嵌入前端并编译 Linux amd64
pushd "%SERVER%"
if errorlevel 1 goto :fail
set "PACK_ATTEMPTED=1"
go run ./tools/packfrontend "%WEB%\dist" "internal/packed/packed.go" "%WEB%\.env.production"
if errorlevel 1 (
    popd
    goto :fail
)
if not exist "internal\packed\packed.go" (
    echo [错误] GoFrame 前端资源注册文件没有生成。
    popd
    goto :fail
)
set "CGO_ENABLED=0"
set "GOOS=linux"
set "GOARCH=amd64"
go build -trimpath -ldflags "-s -w" -o "%OUT%\hotgo" .
set "BUILD_ERROR=%ERRORLEVEL%"
set "CGO_ENABLED="
set "GOOS="
set "GOARCH="
del /q "internal\packed\packed.go" >nul 2>&1
if exist "internal\packed\packed.go" (
    echo [错误] 无法清理构建时生成的资源注册文件。
    popd
    goto :fail
)
popd
if not "%BUILD_ERROR%"=="0" goto :fail

echo.
echo [4/4] 使用 UPX 压缩并校验
where upx.exe >nul 2>&1
if not errorlevel 1 (
    upx.exe --lzma -f "%OUT%\hotgo"
    if errorlevel 1 goto :upx_failed
    upx.exe -t "%OUT%\hotgo"
    if errorlevel 1 goto :upx_failed
    goto :upx_done
)
where wsl.exe >nul 2>&1
if errorlevel 1 goto :upx_missing
wsl.exe --exec sh -lc "command -v upx >/dev/null 2>&1"
if errorlevel 1 goto :upx_missing
set "WSL_OUT="
for /f "delims=" %%P in ('wsl.exe --exec wslpath -a "%OUT%\hotgo" 2^>nul') do set "WSL_OUT=%%P"
if not defined WSL_OUT goto :upx_missing
wsl.exe --exec upx --lzma -f "%WSL_OUT%"
if errorlevel 1 goto :upx_failed
wsl.exe --exec upx -t "%WSL_OUT%"
if errorlevel 1 goto :upx_failed

goto :upx_done

:upx_done
echo.
echo ============================================
echo 打包完成：%OUT%
echo 可执行文件：hotgo（Linux amd64，前后端代码和前端资源同文件）
echo 运行配置及可写数据仍位于 config\ 和 logs\
echo Linux 启动：cd build ^&^& chmod +x hotgo ^&^& ./hotgo
for %%I in ("%OUT%\hotgo") do echo 文件大小：%%~zI 字节
echo ============================================
endlocal
exit /b 0

:build_frontend
where node.exe >nul 2>&1
if errorlevel 1 (
    echo [错误] 构建前端需要 Node.js。
    exit /b 1
)
where npm >nul 2>&1
if errorlevel 1 (
    echo [错误] 找不到 npm，无法执行前端构建。
    exit /b 1
)
if not exist "%WEB%\node_modules\.bin\vite.cmd" (
    where pnpm >nul 2>&1
    if not errorlevel 1 (
        call pnpm install --frozen-lockfile
    ) else (
        where npx >nul 2>&1
        if errorlevel 1 (
            echo [错误] 依赖未安装，且找不到 pnpm 或 npx。
            exit /b 1
        )
        call npx --yes pnpm@9 install --frozen-lockfile
    )
    if errorlevel 1 exit /b 1
)
pushd "%WEB%"
if errorlevel 1 exit /b 1
call npm run build
set "FRONTEND_ERROR=%ERRORLEVEL%"
popd
if not "%FRONTEND_ERROR%"=="0" exit /b %FRONTEND_ERROR%
exit /b 0

:upx_failed
echo [错误] UPX 压缩或完整性测试失败。
goto :fail

:upx_missing
echo [错误] 找不到 UPX：请将 upx.exe 加入 PATH，或确保 WSL 中可运行 upx。

goto :fail

:fail
if defined PACK_ATTEMPTED if exist "%SERVER%\internal\packed\packed.go" del /q "%SERVER%\internal\packed\packed.go" >nul 2>&1
echo.
echo [错误] 打包失败；build 输出已保留用于排查。
endlocal
exit /b 1
@echo off
chcp 65001 >nul
setlocal EnableExtensions DisableDelayedExpansion
cd /d "%~dp0" || exit /b 1

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"
set "SERVER=%ROOT%\server"
set "WEB=%ROOT%\web"
set "OUT=%ROOT%\build"
if defined BUILD_OUT (
    for %%I in ("%BUILD_OUT%") do set "OUT=%%~fI"
)

set "SKIPWEB="
if /i "%~1"=="skipweb" (
    set "SKIPWEB=1"
    if not "%~2"=="" (
        echo [错误] 用法：build.bat [skipweb]；前端基路径和 API 前缀请在 web\.env.production 中配置。
        goto :fail
    )
) else (
    if not "%~1"=="" (
        echo [错误] 用法：build.bat [skipweb]；前端基路径和 API 前缀请在 web\.env.production 中配置。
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
if not exist "%SERVER%\config\config.example.yaml" (
    echo [错误] 找不到服务端示例配置。
    goto :fail
)

echo 前端基路径和后端管理 API 前缀均由 web\.env.production 配置。
echo.
echo [1/3] 构建前端（生产模式压缩）

echo.
if defined SKIPWEB (
    echo    跳过前端构建，复用 web\dist。
) else (
    call :build_frontend
    if errorlevel 1 goto :fail
)

echo.
echo [2/3] 在隔离目录准备运行配置、嵌入前端并编译 Linux amd64
set "TMPROOT=%TEMP%\hotgo-build-%RANDOM%%RANDOM%"
mkdir "%TMPROOT%" >nul 2>&1
if not defined TMPROOT (
    echo [错误] 无法创建隔离构建目录。
    goto :fail
)
set "STAGE=%TMPROOT%\build"
set "SRCDIR=%TMPROOT%\server"
mkdir "%STAGE%" >nul 2>&1
mkdir "%SRCDIR%" >nul 2>&1

REM 服务端源码、配置和前端资源都只在隔离临时目录准备，绝不触碰源码目录或旧 build。
robocopy "%SERVER%" "%SRCDIR%" /E /XD .git node_modules >nul
if errorlevel 8 (
    echo [错误] 复制服务端源码到隔离目录失败。
    goto :cleanup_fail
)
if not exist "%SRCDIR%\main.go" (
    echo [错误] 隔离目录中缺少服务端入口。
    goto :cleanup_fail
)

echo    在隔离目录嵌入前端资源并编译
pushd "%SRCDIR%"
if errorlevel 1 goto :cleanup_fail

go run ./tools/packfrontend "%WEB%\dist" "internal\packed\packed.go" "%WEB%\.env.production"
if errorlevel 1 (
    popd
    goto :cleanup_fail
)
if not exist "internal\packed\packed.go" (
    echo [错误] GoFrame 前端资源注册文件没有生成。
    popd
    goto :cleanup_fail
)
set "CGO_ENABLED=0"
set "GOOS=linux"
set "GOARCH=amd64"
go build -trimpath -ldflags "-s -w" -o "%STAGE%\hotgo" .
set "BUILD_ERROR=%ERRORLEVEL%"
set "CGO_ENABLED="
set "GOOS="
set "GOARCH="
popd
if not "%BUILD_ERROR%"=="0" goto :cleanup_fail

REM 配置模板在隔离源码副本上生成，不包含密钥/证书/运行数据。
xcopy "%SRCDIR%\config" "%STAGE%\config\" /E /I /Y /Q >nul
if errorlevel 1 goto :cleanup_fail
if not exist "%STAGE%\config\config.example.yaml" (
    echo [错误] 隔离目录中缺少配置模板。
    goto :cleanup_fail
)

echo.
echo [3/3] 使用 UPX 压缩并校验临时产物
call :upx "%STAGE%\hotgo"
if errorlevel 1 goto :cleanup_fail

REM 目标目录校验成功后，由 go 工具只覆盖发布产物，保留旧运行数据。
for %%I in ("%OUT%") do set "OUT_ABS=%%~fI"
pushd "%SERVER%"
go run ./tools/packrelease --root="%ROOT%" --server="%SERVER%" --web="%WEB%" --env="%WEB%\.env.production" --dist="%WEB%\dist" --config-template="%STAGE%\config" --output="%OUT_ABS%"
set "RELEASE_ERROR=%ERRORLEVEL%"
popd
if not "%RELEASE_ERROR%"=="0" goto :cleanup_fail

echo.
echo ============================================
echo 打包完成：%OUT%
echo 可执行文件：hotgo（Linux amd64，前后端代码和前端资源同文件）
echo 运行配置及可写数据仍位于 config\ 和 logs\
echo Linux 启动：cd build ^&^& chmod +x hotgo ^&^& ./hotgo
echo ============================================
call :cleanup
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
        where corepack >nul 2>&1
        if not errorlevel 1 (
            call corepack pnpm install --frozen-lockfile
        ) else (
            where npx >nul 2>&1
            if errorlevel 1 (
                echo [错误] 依赖未安装，且找不到 pnpm、corepack 或 npx。
                exit /b 1
            )
            call npx --yes pnpm@10 install --frozen-lockfile
        )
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

:upx
where upx.exe >nul 2>&1
if not errorlevel 1 (
    upx.exe --lzma -f "%~1"
    if errorlevel 1 exit /b 1
    upx.exe -t "%~1"
    if errorlevel 1 exit /b 1
    exit /b 0
)
where wsl.exe >nul 2>&1
if errorlevel 1 (
    echo [错误] 找不到 UPX：请将 upx.exe 加入 PATH，或确保 WSL 中可运行 upx。
    exit /b 1
)
wsl.exe --exec sh -lc "command -v upx >/dev/null 2>&1"
if errorlevel 1 (
    echo [错误] 找不到 UPX：请将 upx.exe 加入 PATH，或确保 WSL 中可运行 upx。
    exit /b 1
)
set "WSL_BIN="
for /f "delims=" %%P in ('wsl.exe --exec wslpath -a "%~1" 2^>nul') do set "WSL_BIN=%%P"
if not defined WSL_BIN (
    echo [错误] 无法转换 WSL 路径。
    exit /b 1
)
wsl.exe --exec upx --lzma -f "%WSL_BIN%"
if errorlevel 1 exit /b 1
wsl.exe --exec upx -t "%WSL_BIN%"
if errorlevel 1 exit /b 1
exit /b 0

:cleanup
if defined TMPROOT rd /s /q "%TMPROOT%" >nul 2>&1
exit /b 0

:cleanup_fail
echo.
echo [错误] 打包失败；旧发布目录保持不变。
call :cleanup
goto :fail

:fail
echo [错误] 打包失败；运行数据和旧发布目录未被删除。
endlocal
exit /b 1

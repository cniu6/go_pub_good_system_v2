@echo off
REM =====================================================
REM HotGo 一键打包脚本（Windows -> Linux amd64 交叉编译）
REM 产物：build/ 目录，拷贝到 Linux 后直接 ./hotgo 运行
REM
REM 用法：
REM   build.bat                     全量打包，后台入口默认 /admin
REM   build.bat <入口名>            全量打包，隐藏后台入口，如 build.bat sys-mgr-x8
REM   build.bat skipweb [入口名]    跳过前端构建（沿用已有 web/dist）
REM =====================================================
setlocal enabledelayedexpansion
set ROOT=%~dp0
set OUT=%ROOT%build

if /i "%~1"=="skipweb" (
    set SKIPWEB=1
    set ADMIN_ENTRY=%~2
) else (
    set ADMIN_ENTRY=%~1
)
if not defined ADMIN_ENTRY set ADMIN_ENTRY=admin
echo    后台入口路径: /%ADMIN_ENTRY%

echo == [1/4] 前端构建 ==
if defined SKIPWEB (
    echo    跳过前端构建，使用已有 web\dist
) else (
    REM 隐藏入口注入前端环境变量（vite 构建期生效，app.config.js 同步）
    set VITE_PUBLIC_PATH=/%ADMIN_ENTRY%
    set VITE_GLOB_API_URL_PREFIX=/%ADMIN_ENTRY%
    where pnpm >nul 2>&1
    if errorlevel 1 (
        REM lockfileVersion 9.0 -> 固定 pnpm@9，避免 pnpm12 供应链策略误杀
        echo    未找到 pnpm，使用 npx pnpm@9
        set PNPM=call npx pnpm@9
    ) else (
        set PNPM=call pnpm
    )
    pushd "%ROOT%web"
    if exist "node_modules" (
        echo    node_modules 已存在，跳过 install
    ) else (
        !PNPM! install || goto :err
    )
    !PNPM! run build || goto :err
    popd
)
if not exist "%ROOT%web\dist\index.html" (
    echo [警告] web\dist 不存在，将只打包后端（纯API模式）
    set NOWEB=1
)

echo == [2/4] 准备产物目录 ==
if exist "%OUT%" rd /s /q "%OUT%"
mkdir "%OUT%\logs"
xcopy /e /i /y /q "%ROOT%server\config" "%OUT%\config\" >nul
REM 清理运行时残留数据，只保留目录
rd /s /q "%OUT%\config\storage\cache" "%OUT%\config\storage\diskqueue" 2>nul
mkdir "%OUT%\config\storage\cache"
mkdir "%OUT%\config\storage\diskqueue"

echo == [3/4] 拷贝运行时依赖 ==
REM 配置文件：优先用户已有的 config.yaml，否则用示例生成
if exist "%OUT%\config\config.yaml" (
    echo    使用已有 server\config\config.yaml
) else (
    copy /y "%OUT%\config\config.example.yaml" "%OUT%\config\config.yaml" >nul
    echo    [提示] 无 config.yaml，已用示例文件生成，部署前请修改数据库等配置
)
REM 生产模式：mode=product / debug=false / 隐藏入口前缀
powershell -NoProfile -ExecutionPolicy Bypass -File "%ROOT%deploy\pack_config.ps1" "%OUT%\config\config.yaml" "%ADMIN_ENTRY%"
if errorlevel 1 (
    echo [警告] config 生产化补丁失败，请手工把 system.mode 改为 product
) else (
    echo    config 已生产化：mode=product / debug=false / 入口=/%ADMIN_ENTRY%
)
REM 前端产物放到入口路径下（vite base=/%ADMIN_ENTRY%）
if not defined NOWEB (
    xcopy /e /i /y /q "%ROOT%web\dist" "%OUT%\config\public\%ADMIN_ENTRY%\" >nul
)

echo == [4/4] 交叉编译 linux/amd64 ==
pushd "%ROOT%server"
set CGO_ENABLED=0
set GOOS=linux
set GOARCH=amd64
go build -ldflags "-s -w" -o "%OUT%\hotgo" main.go || goto :err
popd

echo.
echo ============================================
echo  打包完成: %OUT%
echo  部署方式: 整个 build 目录上传后执行
echo            cd build ^&^& chmod +x hotgo ^&^& ./hotgo
echo  后台入口: http://服务器IP:8000/%ADMIN_ENTRY%
echo  前台页面: http://服务器IP:8000/  ^(home^)
echo ============================================
endlocal
exit /b 0

:err
echo.
echo [错误] 打包失败，请检查上方输出
popd 2>nul
endlocal
exit /b 1

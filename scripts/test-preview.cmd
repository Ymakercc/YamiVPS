@echo off
rem Double-click to download this branch and run its checks. Safe to keep and run again.
rem Everything stays in %LOCALAPPDATA%\YamiVPS-Test. Git handles the GitHub sign-in.
setlocal
chcp 65001 >nul
set "YV_REPO=https://github.com/Ymakercc/YamiVPS.git"
set "YV_BRANCH=claude/project-thread-8fme1y"
set "YV_SOURCE=%LOCALAPPDATA%\YamiVPS-Test\source"
where git >nul 2>nul || (echo 缺少 Git。请运行 winget install Git.Git，然后重新打开本脚本。 & pause & exit /b 1)
where pwsh >nul 2>nul || (echo 缺少 PowerShell 7。请运行 winget install Microsoft.PowerShell，然后重新打开本脚本。 & pause & exit /b 1)
if not exist "%YV_SOURCE%\.git" (git clone --branch "%YV_BRANCH%" --single-branch "%YV_REPO%" "%YV_SOURCE%" || (echo 下载失败。请检查网络，或用有权限的 GitHub 账户登录后重试。 & pause & exit /b 1))
rem One line: the update may replace this file while it runs.
pwsh -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%YV_SOURCE%\scripts\test-preview.ps1" -Branch "%YV_BRANCH%" & pause & exit /b

@echo off
rem SuperWork local launcher: wakes the WSL VM and checks the stack, then opens the console.
setlocal
echo Starting SuperWork (WSL Ubuntu-24.04)...
wsl -d Ubuntu-24.04 -- bash -lc "bash ~/superwork/distro/scripts/status.sh"
if errorlevel 1 (
  echo.
  echo SuperWork failed to start. Check distro status inside WSL.
  pause
  exit /b 1
)
start "" http://127.0.0.1:8080
endlocal

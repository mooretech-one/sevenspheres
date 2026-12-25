@echo off
setlocal
cd /d "%~dp0"
where bash >nul 2>&1 && (
  "%ProgramFiles%\Git\bin\bash.exe" -lc "$HOME/bin/setup-project-venv \"$(pwd -W)\"" && exit /b 0
)
echo Run: python -m venv .venv ^&^& .venv\Scripts\pip install -r requirements.txt
exit /b 1

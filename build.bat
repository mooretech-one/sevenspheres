@echo off
setlocal
cd /d "%~dp0"
where bash >nul 2>&1 && (
  "%ProgramFiles%\Git\bin\bash.exe" -lc "$HOME/bin/build-project \"$(pwd -W)\" windows" && exit /b 0
)
echo Build on Windows: run setup-venv.bat first, then:
echo   .venv\Scripts\python -m pip install pyinstaller
echo   .venv\Scripts\python %USERPROFILE%\bin\build-pyinstaller-app.py --project-dir . ...
echo Or install Git Bash and re-run build.bat
exit /b 1

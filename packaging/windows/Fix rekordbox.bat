@echo off
chcp 65001 >nul
"%~dp0RekordboxFix.exe" fixpaths
set "RC=%ERRORLEVEL%"
echo.
if "%RC%"=="0" echo Finished. If rekordbox was repaired, open it now.
if "%RC%"=="2" echo Nothing was changed.
if not "%RC%"=="0" if not "%RC%"=="2" echo Something needs attention. Read the messages above.
pause
exit /b %RC%

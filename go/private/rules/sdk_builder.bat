@echo off
setlocal
rem The first argument is an output in the SDK command directory. When
rem building the rules_go builder, it is followed by the builder sources.
set "scratch=%~f1.gotmp"
set "GOCACHE=%scratch%\cache"
set "GOPATH=%scratch%\gopath"

set "GO111MODULE=on"
"%GO_BINARY%" build -C "%~dp1." -o ./ %SDK_PACKAGES%
if not %ERRORLEVEL% equ 0 goto cleanup
set "GO111MODULE=off"
if not "%~2"=="" "%GO_BINARY%" build -o %*

:cleanup
set "result=%ERRORLEVEL%"
rmdir /s /q "%scratch%"
mkdir "%scratch%"
exit /b %result%

@echo off
setlocal
set CGO_ENABLED=0
set GOPROXY=off
set GOSUMDB=off

echo Building cp-self.exe (pure Go stdlib, offline)...
go build -trimpath -ldflags "-s -w -H=windowsgui" -o cp-self.exe ./cmd/cp-self
if errorlevel 1 (
    echo Build failed.
    exit /b 1
)
echo Build succeeded: cp-self.exe
dir cp-self.exe | findstr /i "cp-self.exe"
endlocal

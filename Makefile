SHELL := powershell.exe
.SHELLFLAGS := -NoProfile -Command

APP := pg
PKG := .\pg
DIST := dist\$(APP)

.PHONY: pg-all pg-linux-amd64 pg-linux-arm64 pg-windows-amd64 pg-windows-arm64

pg-all: pg-linux-amd64 pg-linux-arm64 pg-windows-amd64 pg-windows-arm64

pg-linux-amd64:
	if (-not (Test-Path '$(DIST)')) { New-Item -ItemType Directory -Path '$(DIST)' -Force | Out-Null }
	$$env:CGO_ENABLED='0'; $$env:GOOS='linux'; $$env:GOARCH='amd64'; go build -o '$(DIST)\$(APP)-linux-amd64' '$(PKG)'

pg-linux-arm64:
	if (-not (Test-Path '$(DIST)')) { New-Item -ItemType Directory -Path '$(DIST)' -Force | Out-Null }
	$$env:CGO_ENABLED='0'; $$env:GOOS='linux'; $$env:GOARCH='arm64'; go build -o '$(DIST)\$(APP)-linux-arm64' '$(PKG)'

pg-windows-amd64:
	if (-not (Test-Path '$(DIST)')) { New-Item -ItemType Directory -Path '$(DIST)' -Force | Out-Null }
	$$env:CGO_ENABLED='0'; $$env:GOOS='windows'; $$env:GOARCH='amd64'; go build -o '$(DIST)\$(APP)-windows-amd64.exe' '$(PKG)'

pg-windows-arm64:
	if (-not (Test-Path '$(DIST)')) { New-Item -ItemType Directory -Path '$(DIST)' -Force | Out-Null }
	$$env:CGO_ENABLED='0'; $$env:GOOS='windows'; $$env:GOARCH='arm64'; go build -o '$(DIST)\$(APP)-windows-arm64.exe' '$(PKG)'

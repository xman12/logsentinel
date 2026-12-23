.PHONY: build build-web build-go run dev-go dev-web test clean docker-build docker-up docker-down docker-logs

GO := GO111MODULE=on go

build-web:
	cd web && npm install && npm run build

build-go:
	$(GO) build -o bin/logsentinel ./cmd/server

build: build-web build-go

run: build
	./bin/logsentinel

dev-go:
	$(GO) run ./cmd/server

dev-web:
	cd web && npm run dev

test:
	$(GO) test -v ./...

docker-build:
	docker compose build

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f logsentinel

clean:
	rm -rf bin/ web/dist/

.PHONY: build-macos package-macos
APP := dist/LogSentinel.app
MAC := $(APP)/Contents
build-macos:
	cd web && (test -d node_modules || npm ci) && npm run build
	mkdir -p $(MAC)/MacOS $(MAC)/Helpers $(MAC)/Resources
	mkdir -p dist/AppIcon.iconset
	swift desktop/macos/icon.swift dist/AppIcon.iconset
	iconutil -c icns dist/AppIcon.iconset -o $(MAC)/Resources/AppIcon.icns
	cp desktop/macos/Info.plist $(MAC)/
	$(GO) build -trimpath -o $(MAC)/Helpers/logsentinel ./cmd/server
	swiftc -O -target $$(uname -m)-apple-macos13.0 desktop/macos/main.swift desktop/macos/Key.swift -o $(MAC)/MacOS/LogSentinel
	codesign --force --sign - $(MAC)/Helpers/logsentinel
	codesign --force --sign - $(APP)
	codesign --verify --deep --strict $(APP)

package-macos: build-macos
	mkdir -p dist/installer
	ditto $(APP) dist/installer/LogSentinel.app
	ln -sfn /Applications dist/installer/Applications
	hdiutil create -ov -format UDZO -volname LogSentinel -srcfolder dist/installer dist/LogSentinel.dmg

.PHONY: import-macos
DATA_DIR ?= $(CURDIR)/data
import-macos:
	bash desktop/macos/import.sh "$(abspath $(DATA_DIR))"

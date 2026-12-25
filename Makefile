GOPROXY ?= https://goproxy.io,direct
APP_NAME := goclip
BUNDLE_ID := dev.goclip.app
VERSION := 1.0.0
BUILD_NUM := 1
BUILD_DIR := build
BIN := $(BUILD_DIR)/$(APP_NAME)
APP := $(BUILD_DIR)/$(APP_NAME).app
LDFLAGS := -s -w -X github.com/egoist/mygo.production=1

.PHONY: build bundle vet test race clean

build:
	@mkdir -p $(BUILD_DIR)
	GOPROXY=$(GOPROXY) CGO_ENABLED=0 go build -trimpath -tags mygo_noinspector -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/goclip

bundle: build
	@rm -rf $(APP)
	@mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources
	@cp $(BIN) $(APP)/Contents/MacOS/$(APP_NAME)
	@printf 'APPL????' > $(APP)/Contents/PkgInfo
	@printf '%s\n' \
		'<?xml version="1.0" encoding="UTF-8"?>' \
		'<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
		'<plist version="1.0">' \
		'<dict>' \
		'	<key>CFBundleName</key>' \
		'	<string>$(APP_NAME)</string>' \
		'	<key>CFBundleDisplayName</key>' \
		'	<string>$(APP_NAME)</string>' \
		'	<key>CFBundleIdentifier</key>' \
		'	<string>$(BUNDLE_ID)</string>' \
		'	<key>CFBundleExecutable</key>' \
		'	<string>$(APP_NAME)</string>' \
		'	<key>CFBundlePackageType</key>' \
		'	<string>APPL</string>' \
		'	<key>CFBundleShortVersionString</key>' \
		'	<string>$(VERSION)</string>' \
		'	<key>CFBundleVersion</key>' \
		'	<string>$(BUILD_NUM)</string>' \
		'	<key>LSMinimumSystemVersion</key>' \
		'	<string>14.0</string>' \
		'	<key>LSUIElement</key>' \
		'	<true/>' \
		'	<key>NSHighResolutionCapable</key>' \
		'	<true/>' \
		'	<key>NSSupportsAutomaticGraphicsSwitching</key>' \
		'	<true/>' \
		'</dict>' \
		'</plist>' > $(APP)/Contents/Info.plist
	codesign --force --deep --sign - $(APP)

vet:
	GOPROXY=$(GOPROXY) CGO_ENABLED=0 go vet ./...

test:
	GOPROXY=$(GOPROXY) CGO_ENABLED=0 go test -count=1 -timeout 60s -v ./...

race:
	GOPROXY=$(GOPROXY) CGO_ENABLED=1 go test -race -count=1 -timeout 60s ./...

clean:
	rm -rf $(BUILD_DIR)

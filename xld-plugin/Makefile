# Builds XLDCTDBPlugin.bundle: Objective-C shim + ctdbtools Go core (c-archive),
# universal arm64 + x86_64. Needs only Go and the Xcode Command Line Tools.

VERSION  := $(shell sed -n 's/.*const Version = "\(.*\)".*/\1/p' ../internal/version/version.go)
BUNDLE   := build/XLDCTDBPlugin.bundle
BIN      := $(BUNDLE)/Contents/MacOS/XLDCTDBPlugin
ARCHS    := arm64 x86_64
MINOS    := 13.0
XLD_PLUGINS := $(HOME)/Library/Application Support/XLD/PlugIns
# The file attached to a release; lands beside the CLI binaries.
DIST_DIR := ../dist
DIST_ZIP := $(DIST_DIR)/XLDCTDBPlugin-macos-universal.zip

GOARCH_arm64  := arm64
GOARCH_x86_64 := amd64

.PHONY: all check dist clean install uninstall
.SECONDARY:

all: $(BIN)

GO_SRC  := $(wildcard bridge/*.go bridge/*.h) $(shell find ../internal -name '*.go' -not -name '*_test.go')
OBJC_SRC := $(wildcard plugin/*.m)
OBJC_HDR := $(wildcard plugin/*.h)

build/%/libctdbbridge.a: $(GO_SRC)
	mkdir -p build/$*
	CGO_ENABLED=1 GOOS=darwin GOARCH=$(GOARCH_$*) \
	CC="clang -arch $* -mmacosx-version-min=$(MINOS)" \
	go build -buildmode=c-archive -ldflags="-s -w" -o $@ ./bridge

build/%/XLDCTDBPlugin: $(OBJC_SRC) $(OBJC_HDR) build/%/libctdbbridge.a
	clang -arch $* -mmacosx-version-min=$(MINOS) -bundle -fobjc-arc -O2 -Wall \
		-Ibuild/$* -Ibridge -o $@ $(OBJC_SRC) build/$*/libctdbbridge.a \
		-framework Cocoa -framework CoreFoundation -framework Security -lresolv

$(BIN): $(foreach a,$(ARCHS),build/$(a)/XLDCTDBPlugin) plugin/Info.plist ../internal/version/version.go Makefile
	mkdir -p $(BUNDLE)/Contents/MacOS
	lipo -create $(foreach a,$(ARCHS),build/$(a)/XLDCTDBPlugin) -output $@
	cp plugin/Info.plist $(BUNDLE)/Contents/Info.plist
	plutil -replace CFBundleShortVersionString -string "$(VERSION)" $(BUNDLE)/Contents/Info.plist
	codesign --force --sign - $(BUNDLE)

# Checks the built bundle without XLD: both architectures present, signature
# and Info.plist valid, and each slice loads and reports the core's version.
check: all
	@lipo -archs $(BIN) | tr ' ' '\n' | sort | tr '\n' ' ' | grep -q "arm64 x86_64" || { echo "bundle is not universal"; exit 1; }
	codesign --verify --strict $(BUNDLE)
	plutil -lint $(BUNDLE)/Contents/Info.plist
	@plutil -extract CFBundleShortVersionString raw $(BUNDLE)/Contents/Info.plist | grep -qx "$(VERSION)" || { echo "bundle version is not $(VERSION)"; exit 1; }
	scripts/check-bundle.sh $(BUNDLE) $(VERSION)

# Packages the bundle for release.
dist: all
	mkdir -p $(DIST_DIR)
	rm -f $(DIST_ZIP)
	ditto -c -k --keepParent $(BUNDLE) $(DIST_ZIP)
	@echo "Packaged $(DIST_ZIP) (plugin $(VERSION))"

install: all
	rm -rf "$(XLD_PLUGINS)/XLDCTDBPlugin.bundle"
	cp -R $(BUNDLE) "$(XLD_PLUGINS)/"

uninstall:
	rm -rf "$(XLD_PLUGINS)/XLDCTDBPlugin.bundle"

clean:
	rm -rf build

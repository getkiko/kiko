.PHONY: test core macos-app
test:
	cd app && go test ./...
	$(MAKE) -C app/mygo test

# kiko-core is the Rust core (KIKO_CORE_RS, default core-rs/), or the Go core
# of the core/ submodule with KIKO_CORE_KIND=go.
core:
	scripts/release/core.sh "$$(go env GOHOSTOS)" "$$(go env GOHOSTARCH)" app/build/core

macos-app: core
	$(MAKE) -C app oneclick-macos KIKO_CORE="$(CURDIR)/app/build/core/kiko-core"
	$(MAKE) -C app mygo-app

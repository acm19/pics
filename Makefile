.DELETE_ON_ERROR:

BINARY_NAME_CLI=pics
BINARY_NAME_UI=pics-ui

# Tool versions
# renovate: datasource=go depName=github.com/goreleaser/goreleaser/v2
GORELEASER_VERSION=v2.20.7
# renovate: datasource=go depName=github.com/wailsapp/wails/v3
WAILS_VERSION=v3.2.0
# renovate: datasource=github-tags depName=exiftool/exiftool versioning=loose
EXIFTOOL_VERSION=13.72
# renovate: datasource=github-releases depName=tjko/jpegoptim extractVersion=^v(?<version>.*)$
JPEGOPTIM_VERSION=1.5.7
# Windows jpegoptim builds from XhmikosR/jpegoptim-windows use toolchain-specific asset names
# (not managed by tjko/jpegoptim bumps so Windows asset filenames never silently 404).
JPEGOPTIM_WINDOWS_VERSION=1.5.6-rel1
JPEGOPTIM_WINDOWS_ASSET=jpegoptim-1.5.6-rel1-win64-msvc-2022-mozjpeg331-static-ltcg.zip

# Tool commands
GORELEASER := go run github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)
WAILS := go run github.com/wailsapp/wails/v3/cmd/wails3@$(WAILS_VERSION)

.DEFAULT_GOAL := help

.PHONY: help
.SILENT: help
help:
	echo "Available targets:"
	echo ""
	echo "Build:"
	echo "  make build            - Build CLI application (alias for build-cli)"
	echo "  make build-cli        - Build CLI application"
	echo "  make build-ui         - Build UI application (downloads binaries if needed)"
	echo "  make build-all        - Build both CLI and UI applications"
	echo "  make local-install    - Build and install CLI to ~/bin"
	echo ""
	echo "Development:"
	echo "  make dev-ui           - Run UI in development mode"
	echo "  make run ARGS=\"...\"   - Run CLI with arguments (e.g., make run ARGS=\"parse /src /dst\")"
	echo "  make test             - Run all tests"
	echo "  make tidy             - Tidy all go modules"
	echo "  make clean            - Clean all build artefacts and temporary files"
	echo ""
	echo "Release:"
	echo "  make release-snapshot - Create release snapshot"
	echo "  make release-test     - Validate release configuration"
	echo ""
	echo "Binary downloads:"
	echo "  make download-binaries - Download all platform binaries"
	echo ""
	echo "Infrastructure (AWS):"
	echo "  make infra-deploy     - Deploy infrastructure"
	echo "  make infra-status     - Show infrastructure status"
	echo "  make infra-outputs    - Show infrastructure outputs"
	echo "  make infra-bucket-name - Show S3 bucket name"
	echo "  make infra-validate   - Validate infrastructure configuration"
	echo "  make infra-empty-bucket - Empty S3 bucket"
	echo "  make infra-delete     - Delete infrastructure"
	echo "  make infra-help       - Show infrastructure help"

.PHONY: build
build: build-cli

.PHONY: clean
.SILENT: clean
clean:
	echo "Cleaning build artefacts..."
	rm -f $(BINARY_NAME_CLI)
	rm -f $(BINARY_NAME_UI)
	rm -rf apps/ui/build/bin
	rm -rf dist/
	echo "Cleaning downloaded binaries..."
	rm -rf apps/ui/build/resources
	echo "Cleaning runtime extracted binaries..."
	rm -rf /tmp/pics-ui-tools
	echo "Cleaning temporary download directories..."
	rm -rf /tmp/pics-exiftool-* /tmp/pics-jpegoptim-*
	echo "✓ Clean complete"

.PHONY: build-cli
.SILENT: build-cli
build-cli:
	echo "Building CLI..."
	cd apps/cli && go build -ldflags="-s -w" -o ../../$(BINARY_NAME_CLI)
	echo "✓ Built $(BINARY_NAME_CLI)"

.PHONY: local-install
.SILENT: local-install
local-install: build-cli
	echo "Installing $(BINARY_NAME_CLI) to ~/bin..."
	mkdir -p ~/bin
	cp $(BINARY_NAME_CLI) ~/bin/$(BINARY_NAME_CLI)
	echo "✓ Installed $(BINARY_NAME_CLI) to ~/bin/$(BINARY_NAME_CLI)"

.PHONY: build-ui
.SILENT: build-ui
build-ui: \
	apps/ui/build/resources/windows/exiftool.exe \
	apps/ui/build/resources/windows/jpegoptim.exe \
	apps/ui/build/resources/darwin/exiftool \
	apps/ui/build/resources/darwin/jpegoptim \
	apps/ui/build/resources/linux/exiftool \
	apps/ui/build/resources/linux/jpegoptim
	echo "Building UI..."
	mkdir -p apps/ui/frontend/dist && touch apps/ui/frontend/dist/.gitkeep
	cd apps/ui && $(WAILS) generate bindings
	cd apps/ui/frontend && npm ci && npm run build
	mkdir -p apps/ui/build/bin
	cd apps/ui && go build -tags production -trimpath -ldflags="-s -w" -o build/bin/$(BINARY_NAME_UI) .
	echo "✓ Built $(BINARY_NAME_UI)"

.PHONY: build-all
.SILENT: build-all
build-all: build-cli build-ui
	echo "✓ Built all applications"

.PHONY: dev-ui
.SILENT: dev-ui
dev-ui:
	echo "Starting UI in development mode..."
	mkdir -p apps/ui/frontend/dist && touch apps/ui/frontend/dist/.gitkeep
	cd apps/ui && $(WAILS) generate bindings
	if [ ! -x apps/ui/frontend/node_modules/.bin/vite ]; then \
		cd apps/ui/frontend && npm ci; \
	fi
	set -eu; \
		if curl -fsS http://127.0.0.1:9245 >/dev/null 2>&1; then \
			echo "Error: port 9245 is already in use." >&2; \
			exit 1; \
		fi; \
		(cd apps/ui/frontend && exec ./node_modules/.bin/vite) & \
		VITE_PID=$$!; \
		trap 'kill "$$VITE_PID" 2>/dev/null || true; wait "$$VITE_PID" 2>/dev/null || true' EXIT; \
		trap 'exit 130' INT; \
		trap 'exit 143' TERM; \
		ready=0; \
		for _ in $$(seq 1 30); do \
			if ! kill -0 "$$VITE_PID" 2>/dev/null; then \
				echo "Error: Vite dev server exited unexpectedly." >&2; \
				exit 1; \
			fi; \
			if curl -fsS http://127.0.0.1:9245 >/dev/null 2>&1; then \
				ready=1; \
				break; \
			fi; \
			sleep 0.5; \
		done; \
		if [ "$$ready" -ne 1 ]; then \
			echo "Error: Vite dev server did not become ready on http://127.0.0.1:9245." >&2; \
			exit 1; \
		fi; \
		cd apps/ui && FRONTEND_DEVSERVER_URL=http://127.0.0.1:9245 go run .

.PHONY: run
.SILENT: run
run:
	cd apps/cli && go run . $(ARGS)

.PHONY: test
.SILENT: test
test:
	echo "Running tests..."
	mkdir -p apps/ui/frontend/dist && touch apps/ui/frontend/dist/.gitkeep
	go test -v ./...
	cd apps/cli && go test -v ./...
	cd apps/ui && go test -v ./...
	cd apps/ui/frontend && npm test
	echo "✓ All tests passed"

.PHONY: tidy
.SILENT: tidy
tidy:
	echo "Tidying modules..."
	go mod tidy
	cd apps/cli && go mod tidy
	cd apps/ui && go mod tidy
	echo "✓ Modules tidied"

# Windows binaries
apps/ui/build/resources/windows/exiftool.exe:
	@echo "Downloading exiftool $(EXIFTOOL_VERSION) for Windows..."
	@mkdir -p apps/ui/build/resources/windows
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-exiftool-windows.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o exiftool.zip "https://sourceforge.net/projects/exiftool/files/exiftool-$(EXIFTOOL_VERSION)_64.zip/download"; \
		unzip -q exiftool.zip; \
		chmod -R u+w .; \
		rm -rf "$(CURDIR)/apps/ui/build/resources/windows/exiftool_files"; \
		cp -r "exiftool-$(EXIFTOOL_VERSION)_64/exiftool_files" "$(CURDIR)/apps/ui/build/resources/windows/exiftool_files"; \
		cp "exiftool-$(EXIFTOOL_VERSION)_64"/exiftool*.exe "$(CURDIR)/apps/ui/build/resources/windows/exiftool.exe"
	@echo "✓ exiftool.exe downloaded"

apps/ui/build/resources/windows/jpegoptim.exe:
	@echo "Downloading jpegoptim for Windows..."
	@mkdir -p apps/ui/build/resources/windows
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-jpegoptim-windows.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o jpegoptim.zip "https://github.com/XhmikosR/jpegoptim-windows/releases/download/$(JPEGOPTIM_WINDOWS_VERSION)/$(JPEGOPTIM_WINDOWS_ASSET)"; \
		unzip -q jpegoptim.zip; \
		chmod -R u+w .; \
		cp jpegoptim-*/jpegoptim.exe "$(CURDIR)/apps/ui/build/resources/windows/jpegoptim.exe"
	@echo "✓ jpegoptim.exe downloaded"

# macOS binaries
apps/ui/build/resources/darwin/exiftool:
	@echo "Downloading exiftool for macOS..."
	@mkdir -p apps/ui/build/resources/darwin
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-exiftool-darwin.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o exiftool.tar.gz "https://github.com/exiftool/exiftool/archive/refs/tags/$(EXIFTOOL_VERSION).tar.gz"; \
		tar -xzf exiftool.tar.gz; \
		chmod -R u+w .; \
		rm -rf "$(CURDIR)/apps/ui/build/resources/darwin/lib"; \
		cp -r "exiftool-$(EXIFTOOL_VERSION)/lib" "$(CURDIR)/apps/ui/build/resources/darwin/"; \
		cp "exiftool-$(EXIFTOOL_VERSION)/exiftool" "$(CURDIR)/apps/ui/build/resources/darwin/exiftool"; \
		chmod +x "$(CURDIR)/apps/ui/build/resources/darwin/exiftool"
	@echo "✓ exiftool downloaded"

apps/ui/build/resources/darwin/jpegoptim:
	@echo "Downloading jpegoptim for macOS..."
	@mkdir -p apps/ui/build/resources/darwin
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-jpegoptim-darwin.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o jpegoptim.zip "https://github.com/tjko/jpegoptim/releases/download/v$(JPEGOPTIM_VERSION)/jpegoptim-$(JPEGOPTIM_VERSION)-x64-osx.zip"; \
		unzip -q jpegoptim.zip; \
		chmod -R u+w .; \
		cp jpegoptim "$(CURDIR)/apps/ui/build/resources/darwin/jpegoptim"; \
		chmod +x "$(CURDIR)/apps/ui/build/resources/darwin/jpegoptim"
	@echo "✓ jpegoptim downloaded"

# Linux binaries
apps/ui/build/resources/linux/exiftool:
	@echo "Downloading exiftool for Linux..."
	@mkdir -p apps/ui/build/resources/linux
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-exiftool-linux.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o exiftool.tar.gz "https://github.com/exiftool/exiftool/archive/refs/tags/$(EXIFTOOL_VERSION).tar.gz"; \
		tar -xzf exiftool.tar.gz; \
		chmod -R u+w .; \
		rm -rf "$(CURDIR)/apps/ui/build/resources/linux/lib"; \
		cp -r "exiftool-$(EXIFTOOL_VERSION)/lib" "$(CURDIR)/apps/ui/build/resources/linux/"; \
		cp "exiftool-$(EXIFTOOL_VERSION)/exiftool" "$(CURDIR)/apps/ui/build/resources/linux/exiftool"; \
		chmod +x "$(CURDIR)/apps/ui/build/resources/linux/exiftool"
	@echo "✓ exiftool downloaded"

apps/ui/build/resources/linux/jpegoptim:
	@echo "Downloading jpegoptim for Linux..."
	@mkdir -p apps/ui/build/resources/linux
	@set -eu; \
		TMPDIR="$$(mktemp -d /tmp/pics-jpegoptim-linux.XXXXXX)"; \
		trap 'cd "$(CURDIR)" && rm -rf "$$TMPDIR"' EXIT; \
		cd "$$TMPDIR"; \
		curl -fsSL -o jpegoptim.zip "https://github.com/tjko/jpegoptim/releases/download/v$(JPEGOPTIM_VERSION)/jpegoptim-$(JPEGOPTIM_VERSION)-x64-linux.zip"; \
		unzip -q jpegoptim.zip; \
		chmod -R u+w .; \
		cp jpegoptim "$(CURDIR)/apps/ui/build/resources/linux/jpegoptim"; \
		chmod +x "$(CURDIR)/apps/ui/build/resources/linux/jpegoptim"
	@echo "✓ jpegoptim downloaded"

# Convenience target to download all binaries
.PHONY: download-binaries
download-binaries: \
	apps/ui/build/resources/windows/exiftool.exe \
	apps/ui/build/resources/windows/jpegoptim.exe \
	apps/ui/build/resources/darwin/exiftool \
	apps/ui/build/resources/darwin/jpegoptim \
	apps/ui/build/resources/linux/exiftool \
	apps/ui/build/resources/linux/jpegoptim
	@echo ""
	@echo "✓ All binaries ready!"

.PHONY: release-snapshot
.SILENT: release-snapshot
release-snapshot:
	echo "Creating release snapshot..."
	$(GORELEASER) release --snapshot --clean
	echo "✓ Release snapshot created"

.PHONY: release-test
.SILENT: release-test
release-test:
	echo "Validating release configuration..."
	$(GORELEASER) check
	echo "✓ Release configuration valid"

# Infrastructure targets
.PHONY: infra-deploy
infra-deploy:
	$(MAKE) -C infra deploy

.PHONY: infra-empty-bucket
infra-empty-bucket:
	$(MAKE) -C infra empty-bucket

.PHONY: infra-delete
infra-delete:
	$(MAKE) -C infra delete

.PHONY: infra-status
infra-status:
	$(MAKE) -C infra status

.PHONY: infra-outputs
infra-outputs:
	$(MAKE) -C infra outputs

.PHONY: infra-bucket-name
infra-bucket-name:
	$(MAKE) -C infra bucket-name

.PHONY: infra-validate
infra-validate:
	$(MAKE) -C infra validate

.PHONY: infra-help
infra-help:
	$(MAKE) -C infra help

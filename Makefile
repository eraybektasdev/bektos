GOARCH ?= amd64
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS = -s -w -X main.version=$(VERSION)
.PHONY: ui build test run e2e version release-tarball
ui:
	cd web && npm install --no-audit --no-fund && npm run build
	rm -rf internal/ui/dist && cp -R web/out internal/ui/dist && touch internal/ui/dist/.gitkeep
build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/paneld ./cmd/paneld
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/bektos-mcp ./cmd/bektos-mcp
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/bektoswp ./cmd/bektoswp
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags="$(LDFLAGS)" -o bin/linux/panel-agent ./cmd/panel-agent
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags="$(LDFLAGS)" -o bin/linux/paneld ./cmd/paneld
test:
	go vet ./... && go test ./...
# Konteyner e2e paketi (docker + test/deploy-container.sh gerekir); ayrıntı: test/e2e-all.sh
e2e:
	bash test/e2e-all.sh
run: build
	./bin/paneld -db /tmp/bektos.db
version:
	@echo $(VERSION)
# Yerel sürüm paketi: dist/bektos-<sürüm>-linux-{amd64,arm64}.tar.gz + SHA256SUMS (arm64 deneysel, denenmedi).
# Önce arayüz gömülü olmalı (make ui). CI aynısını .github/workflows/release.yml'de yapar.
release-tarball: ui
	rm -rf dist && mkdir -p dist
	set -e; for arch in amd64 arm64; do \
	  name=bektos-$(VERSION)-linux-$$arch; mkdir -p dist/$$name/bin; \
	  for c in paneld panel-agent bektos-mcp bektoswp; do \
	    CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o dist/$$name/bin/$$c ./cmd/$$c; \
	  done; \
	  cp -R install dist/$$name/install; rm -f dist/$$name/install/scripts_test.go; \
	  tar -C dist -czf dist/$$name.tar.gz $$name; rm -rf dist/$$name; \
	done
	cd dist && (sha256sum bektos-*.tar.gz 2>/dev/null || shasum -a 256 bektos-*.tar.gz) > SHA256SUMS

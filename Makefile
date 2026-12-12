GOARCH ?= amd64
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS = -s -w -X main.version=$(VERSION)
.PHONY: ui build test run e2e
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

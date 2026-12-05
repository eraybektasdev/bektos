GOARCH ?= amd64
.PHONY: ui build test run
ui:
	cd web && npm install --no-audit --no-fund && npm run build
	rm -rf internal/ui/dist && cp -R web/out internal/ui/dist && touch internal/ui/dist/.gitkeep
build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/paneld ./cmd/paneld
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/bektos-mcp ./cmd/bektos-mcp
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/bektoswp ./cmd/bektoswp
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags="-s -w" -o bin/linux/panel-agent ./cmd/panel-agent
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags="-s -w" -o bin/linux/paneld ./cmd/paneld
test:
	go vet ./... && go test ./...
run: build
	./bin/paneld -db /tmp/bektos.db

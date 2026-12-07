.PHONY: build run frontend-build test check clean

GO_PACKAGES := ./cmd/... ./internal/... ./web

build: frontend-build
	mkdir -p bin
	go build -ldflags="-X biligo/internal/updates.builtAt=$$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o bin/biligo ./cmd/biligo

run:
	go run ./cmd/biligo

frontend-build:
	cd web && npm ci && npm run check && npm run build

test:
	go test $(GO_PACKAGES)

check:
	cd web && npm run check && npm run build
	go vet $(GO_PACKAGES)
	BILIGO_VERIFY_WEB=1 go test $(GO_PACKAGES)

clean:
	rm -rf bin web/dist
	mkdir -p web/dist
	touch web/dist/.gitkeep

BINARY  := cinema
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

DIST        := dist
WINDOWS_DIR := $(DIST)/windows-amd64
WINDOWS_PKG := $(DIST)/cinema-windows-amd64-$(VERSION)

.PHONY: all build build-windows package-windows test vet fmt run fixtures clean

all: build

## build: Linux 静态二进制（纯 Go，无 cgo）
build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(BINARY) ./cmd/cinema

## build-windows: Windows x64 交叉编译产物 dist/windows-amd64/cinema.exe + SHA256
build-windows:
	mkdir -p $(WINDOWS_DIR)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' -o $(WINDOWS_DIR)/$(BINARY).exe ./cmd/cinema
	cd $(WINDOWS_DIR) && sha256sum $(BINARY).exe > $(BINARY).exe.sha256
	@ls -l $(WINDOWS_DIR)/$(BINARY).exe && cat $(WINDOWS_DIR)/$(BINARY).exe.sha256

## package-windows: 生成可直接拷到 Windows 的 zip（exe + deploy/windows 脚本 + README）
package-windows: build-windows
	rm -rf $(WINDOWS_PKG) && mkdir -p $(WINDOWS_PKG)
	cp $(WINDOWS_DIR)/$(BINARY).exe $(WINDOWS_DIR)/$(BINARY).exe.sha256 $(WINDOWS_PKG)/
	cp deploy/windows/*.ps1 deploy/windows/cinema.env.example README.md $(WINDOWS_PKG)/
	cd $(DIST) && rm -f $(notdir $(WINDOWS_PKG)).zip && zip -qr $(notdir $(WINDOWS_PKG)).zip $(notdir $(WINDOWS_PKG))
	@ls -lh $(DIST)/$(notdir $(WINDOWS_PKG)).zip

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

## run: 本地运行（覆盖 CINEMA_* 环境变量即可）
run: build
	mkdir -p ./data
	CINEMA_DATA_DIR=$${CINEMA_DATA_DIR:-./data} \
	CINEMA_ADDR=$${CINEMA_ADDR:-127.0.0.1:8080} \
	./bin/$(BINARY)

## fixtures: 重新生成离线演示海报
fixtures:
	go run ./tools/genposters

clean:
	rm -rf bin dist

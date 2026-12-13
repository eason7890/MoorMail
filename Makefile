GO ?= go
BIN := moormail
PKG := ./...

.PHONY: all build run test vet docker docker-up clean fpk

all: build

build:
	CGO_ENABLED=0 $(GO) build -buildvcs=false -trimpath -ldflags "-s -w" -o $(BIN) .

run: build
	MOORMAIL_DATA=./data ./$(BIN)

test:
	$(GO) test $(PKG)

vet:
	$(GO) vet $(PKG)

docker:
	docker build -t moormail:local .

docker-up:
	docker compose up -d --build

clean:
	rm -f $(BIN)
	rm -rf data _smoke _smoke2 _smoke3

# 打包飞牛 fnOS 的 .fpk
fpk:
	./fnos/build-fpk.sh

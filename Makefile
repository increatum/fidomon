# Intel Edison: по умолчанию 64-bit (amd64); для 32-bit образа - make GOARCH=386.
# Статический бинарник без cgo.
GOARCH ?= amd64
BIN    ?= fidomon

.PHONY: build test vet clean
build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags='-s -w' -o $(BIN) .

test:
	go test ./...
	GOARCH=386 go test ./...

vet:
	go vet ./...

clean:
	rm -f $(BIN)

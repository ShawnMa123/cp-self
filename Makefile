.PHONY: test bench vet build-windows clean

test:
	go test -v -race ./...

bench:
	go test -bench=. -benchmem ./internal/search ./internal/store

vet:
	go vet ./...
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOPROXY=off go vet ./...

build-windows:
	mkdir -p build
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOPROXY=off GOSUMDB=off go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/cp-self.exe ./cmd/cp-self
	ls -lh build/cp-self.exe

clean:
	rm -rf build cp-self.exe

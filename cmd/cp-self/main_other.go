//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "cp-self is a native Windows GUI application.")
	fmt.Fprintln(os.Stderr, "Cross-compile on Linux/macOS with:")
	fmt.Fprintln(os.Stderr, `  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOPROXY=off go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/cp-self.exe ./cmd/cp-self`)
	os.Exit(1)
}

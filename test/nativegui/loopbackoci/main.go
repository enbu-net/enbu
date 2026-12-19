//go:build nativeguifixture

// Command loopbackoci hosts one disposable registry for native GUI smoke.
// It never reads credentials, joins an existing registry, or binds a non-loopback address.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/google/go-containerregistry/pkg/registry"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := serve(ctx, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "native OCI fixture:", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, ready io.Writer) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	// Existing Distribution test implementation; all objects live in this
	// process. Do not log registry requests or expose any credential options.
	quiet := log.New(io.Discard, "", 0)
	store := registry.New(registry.Logger(quiet))
	server := &http.Server{
		Handler:           http.MaxBytesHandler(store, 2<<20),
		ErrorLog:          quiet,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       5 * time.Second,
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if _, err := fmt.Fprintf(ready, "oci://%s/native-smoke/close?plain_http=true\n", listener.Addr()); err != nil {
		return err
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

//go:build !nextgui

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"

	"github.com/enbu-net/enbu/pkg/process"
)

func main() {
	if err := process.Harden(); err != nil {
		fmt.Fprintln(os.Stderr, "注意　この端末ではメモリの読み取り保護を有効にできませんでした。")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	// A second interrupt ends the process even while a read of standard input blocks.
	context.AfterFunc(ctx, cancel)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout)
	cancel()
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, errCancel) {
		if errors.Is(err, errReported) {
			log.New(io.Discard, "", 0).Fatal(err)
		}
		log.New(os.Stderr, "", 0).Fatal(explain(err))
	}
}

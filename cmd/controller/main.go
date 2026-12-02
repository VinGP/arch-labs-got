package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"arch-labs/internal/controller/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"arch-labs/internal/facade/app"
)

// @title Групповой чат — лабораторная 6
// @version 1.0
// @description Чаты с шардированием. Сессия передаётся в cookie JSESSIONID.
// @BasePath /
// @securityDefinitions.apikey Session
// @in header
// @name Cookie
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}

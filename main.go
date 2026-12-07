package main

import (
	"log"

	"einfach-mail/internal/app"
)

func main() {
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

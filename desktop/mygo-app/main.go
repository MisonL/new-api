package main

import (
	"log"

	"github.com/MisonL/new-api/desktop/mygo-app/internal/desktop"
)

func main() {
	if err := desktop.Run(); err != nil {
		log.Fatal(err)
	}
}

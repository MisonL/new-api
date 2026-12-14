package main

import (
	"log"

	"github.com/egoist/mygo"
)

func main() {
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:         "New API Desktop",
			Width:         1080,
			Height:        720,
			StateKey:      "main",
			TitleBarStyle: mygo.TitleBarHiddenInset,
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

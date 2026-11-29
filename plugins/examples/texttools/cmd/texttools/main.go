package main

import (
	"log"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugins/examples/texttools"
)

func main() {
	if err := plugin.Serve(texttools.New()); err != nil {
		log.Fatal(err)
	}
}

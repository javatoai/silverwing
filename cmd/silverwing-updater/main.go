package main

import (
	"context"
	"flag"
	"log"
	"os"

	"silverwing-go/internal/appupdate/native"
)

func main() {
	if handled, err := runCodexDesktopRelay(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	job := flag.String("job", "", "prepared application update")
	flag.Parse()
	if *job == "" {
		log.Fatal("missing update handoff")
	}
	if err := native.RunHelper(context.Background(), *job); err != nil {
		log.Fatal(err)
	}
}

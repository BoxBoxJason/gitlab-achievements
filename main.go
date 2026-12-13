// Package main is the gitlab-achievements entry point.
package main

import (
	"log"
	// Embedded so TZ works in images without a zone database.
	_ "time/tzdata"

	appcmd "github.com/boxboxjason/gitlab-achievements/cmd"
)

func main() {
	err := appcmd.Execute()
	if err != nil {
		log.SetFlags(0)
		log.Fatal(err)
	}
}

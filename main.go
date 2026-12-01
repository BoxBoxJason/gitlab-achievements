// Package main is the gitlab-achievements entry point.
package main

import (
	"log"

	appcmd "github.com/boxboxjason/gitlab-achievements/cmd"
)

func main() {
	err := appcmd.Execute()
	if err != nil {
		log.SetFlags(0)
		log.Fatal(err)
	}
}

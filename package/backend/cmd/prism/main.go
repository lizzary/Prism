package main

import (
	"flag"
	"fmt"
	"os"

	"prism/internal/app"
	"prism/internal/engine"
	"prism/internal/platform"
)

var version = "dev"

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--probe-nvidia":
			os.Exit(runGPUProbe())
		case "--gpu-worker":
			if err := engine.RunGPUWorker(os.Stdin, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	plain := flag.Bool("no_tui", false, "print logs and addresses without the terminal interface")
	home := flag.String("home", "", "installation directory (default PRISM_HOME or the executable directory)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	dir, err := platform.Home(*home)
	if err == nil {
		err = app.Run(dir, *plain, version)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Prism:", err)
		os.Exit(1)
	}
}

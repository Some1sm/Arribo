package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

// commands are the words the program takes; without one it is the server.
var commands = map[string]func(args []string) int{
	"healthcheck":   func([]string) int { return runHealthcheck() },
	"gtfs-import":   runGtfsImport,
	"migrate":       runMigrate,
	"delays-export": runLiveDelayExportCLI,
	"gtfsrt-dump":   runGtfsRtDump,
}

// commandFor picks what to run. An unknown word is an error and never the
// server: run next to the live one, a second server would poll every operator
// and open the same history.
func commandFor(args []string) (func() int, error) {
	if len(args) == 0 {
		return runServer, nil
	}
	if run, ok := commands[args[0]]; ok {
		return func() int { return run(args[1:]) }, nil
	}
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	slices.Sort(names)
	return nil, fmt.Errorf("unknown command %q\nusage: arribo [%s]\nwithout a command it starts the server", args[0], strings.Join(names, " | "))
}

func main() {
	run, err := commandFor(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "arribo:", err)
		os.Exit(2)
	}
	os.Exit(run())
}

// runHealthcheck is the container probe (the image has no shell or wget):
// /api/health answers 200 while the HTTP server is up.
func runHealthcheck() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/api/health")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

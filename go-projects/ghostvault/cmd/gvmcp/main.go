package main

import (
	"flag"
	"log"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/mcpbridge"
)

func main() {
	addr := flag.String("listen", ":3751", "MCP HTTP listen address")
	flag.Parse()

	cfg := mcpbridge.LoadConfigFromEnv()
	if err := mcpbridge.Run(*addr, cfg); err != nil {
		log.Fatalf("gvmcp: %v", err)
	}
}

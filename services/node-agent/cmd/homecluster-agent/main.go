package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "version", "--version":
		fmt.Printf("HomeCluster Node Agent %s\n", version)
	case "inventory":
		if err := printInventory(); err != nil {
			fmt.Fprintf(os.Stderr, "inventory collection failed: %v\n", err)
			os.Exit(1)
		}
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printInventory() error {
	host, err := inventory.Collect()
	if err != nil {
		return err
	}

	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(host)
}

func printUsage() {
	fmt.Println("HomeCluster Node Agent")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  homecluster-agent version")
	fmt.Println("  homecluster-agent inventory")
	fmt.Println("  homecluster-agent help")
}

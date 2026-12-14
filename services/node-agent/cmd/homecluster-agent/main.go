package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/discovery"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/localapi"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairtransport"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workerprocess"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "version", "--version":
		fmt.Printf("HomeCluster Node Agent %s\n", version)
	case "inventory":
		var host inventory.HostInventory
		host, err = inventory.Collect()
		if err == nil {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			err = encoder.Encode(host)
		}
	case "serve":
		err = serve()
	case "worker-run":
		err = workerprocess.RunChild(os.Stdin, os.Stdout)
	case "discover":
		err = discoverPeers(os.Args[2:])
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "homecluster-agent:", err)
		os.Exit(1)
	}
}

func serve() error {
	token, err := localapi.LoadOrCreateToken()
	if err != nil {
		return err
	}
	localServer, err := localapi.NewServer(token, version, inventory.Collect)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Keep joined member/controller state fresh while this agent is running.
	go maintainControllerHeartbeat(ctx)
	go runWorkerLoop(ctx, localServer.PairingAuthority)

	hostname, hostErr := os.Hostname()
	if hostErr != nil {
		fmt.Fprintf(os.Stderr, "HomeCluster: could not resolve host name; LAN pairing disabled: %v\n", hostErr)
	} else {
		pairServer, pairErr := pairtransport.NewServer(hostname, pairtransport.DefaultPort, localServer.PairingAuthority)
		if pairErr != nil {
			fmt.Fprintf(os.Stderr, "HomeCluster: LAN pairing listener unavailable: %v\n", pairErr)
		} else {
			go func() {
				if err := pairServer.Serve(ctx); err != nil && ctx.Err() == nil {
					fmt.Fprintf(os.Stderr, "HomeCluster: LAN pairing listener stopped: %v\n", err)
				}
			}()
		}
	}

	fmt.Printf("HomeCluster agent %s listening on %s (loopback only)\n", version, localapi.ListenAddress)
	fmt.Printf("LAN enrollment listener uses private interfaces only on TCP %d\n", pairtransport.DefaultPort)
	return localServer.Serve(ctx)
}


func runWorkerLoop(ctx context.Context, controllerAuthority func() (*pairing.Authority, error)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var lastLogged time.Time
	for {
		workerCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		var err error
		if authority, authorityErr := controllerAuthority(); authorityErr == nil {
			if advanceErr := authority.AdvanceAutoTrainingRuns(); advanceErr != nil && ctx.Err() == nil && time.Since(lastLogged) >= 30*time.Second {
				fmt.Fprintf(os.Stderr, "HomeCluster trainer: %v\\n", advanceErr)
				lastLogged = time.Now()
			}
			err = pairtransport.RunControllerWorkerOnce(workerCtx, authority)
		} else {
			err = pairtransport.RunWorkerOnce(workerCtx)
		}
		cancel()
		if err != nil && ctx.Err() == nil && time.Since(lastLogged) >= 30*time.Second {
			fmt.Fprintf(os.Stderr, "HomeCluster worker: %v\n", err)
			lastLogged = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func maintainControllerHeartbeat(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if _, err := pairtransport.CheckControllerConnection(ctx); err == nil {
			if enabled, isMember, stateErr := pairtransport.ResourceSharingState(); stateErr == nil && enabled && isMember {
				_ = pairtransport.ReportResourcesToController(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func discoverPeers(args []string) error {
	flags := flag.NewFlagSet("discover", flag.ContinueOnError)
	seconds := flags.Int("seconds", 5, "discovery window in seconds")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *seconds < 1 || *seconds > 60 {
		return errors.New("discovery window must be between 1 and 60 seconds")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*seconds+2)*time.Second)
	defer cancel()
	candidates, err := discovery.Browse(ctx, time.Duration(*seconds)*time.Second)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(candidates)
}

func printUsage() {
	fmt.Println("HomeCluster Node Agent")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  homecluster-agent version")
	fmt.Println("  homecluster-agent inventory")
	fmt.Println("  homecluster-agent serve")
	fmt.Println("  homecluster-agent discover [--seconds 5]")
	fmt.Println("  homecluster-agent help")
}

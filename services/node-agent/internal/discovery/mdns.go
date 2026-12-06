package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"
)

const (
	ServiceType = "_homecluster._tcp"
	ServiceDomain = "local."
	ProtocolTXT = "protocol=homecluster.local.v1"
)

type Candidate struct {
	Instance  string   `json:"instance"`
	HostName  string   `json:"host_name"`
	Port      int      `json:"port"`
	ClusterID string   `json:"cluster_id,omitempty"`
	Addresses []string `json:"addresses"`
}

type Advertisement struct {
	server *zeroconf.Server
}

// Advertise publishes only discovery metadata. Announcing a device does not
// authenticate it, approve it, or grant it access to cluster operations.
func Advertise(instance string, port int, nodeID string) (*Advertisement, error) {
	instance = strings.TrimSpace(instance)
	if instance == "" || len(instance) > 63 {
		return nil, errors.New("instance name must contain between 1 and 63 characters")
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("port must be between 1 and 65535")
	}
	if strings.ContainsAny(nodeID, "\r\n\x00") {
		return nil, errors.New("node ID contains invalid characters")
	}

	text := []string{ProtocolTXT}
	if nodeID != "" {
		text = append(text, "cluster_id="+nodeID)
	}
	server, err := zeroconf.Register(instance, ServiceType, ServiceDomain, port, text, nil)
	if err != nil {
		return nil, fmt.Errorf("register HomeCluster discovery service: %w", err)
	}
	return &Advertisement{server: server}, nil
}

func (a *Advertisement) Shutdown() {
	if a != nil && a.server != nil {
		a.server.Shutdown()
	}
}

// Browse returns untrusted candidates found during the supplied time window.
// Consumers must run secure pairing before treating any candidate as trusted.
func Browse(ctx context.Context, wait time.Duration) ([]Candidate, error) {
	if wait <= 0 {
		return nil, errors.New("discovery window must be positive")
	}
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, fmt.Errorf("create mDNS resolver: %w", err)
	}

	browseCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry)
	if err := resolver.Browse(browseCtx, ServiceType, ServiceDomain, entries); err != nil {
		return nil, fmt.Errorf("browse HomeCluster peers: %w", err)
	}

	byKey := make(map[string]Candidate)
	for {
		select {
		case <-browseCtx.Done():
			result := make([]Candidate, 0, len(byKey))
			for _, candidate := range byKey {
				sort.Strings(candidate.Addresses)
				result = append(result, candidate)
			}
			sort.Slice(result, func(i, j int) bool {
				return result[i].Instance < result[j].Instance
			})
			return result, nil
		case entry, ok := <-entries:
			if !ok {
				return nil, errors.New("mDNS discovery stream closed")
			}
			if entry == nil || entry.Port < 1 || entry.Port > 65535 {
				continue
			}
			candidate := Candidate{
				Instance: entry.Instance,
				HostName: strings.TrimSuffix(entry.HostName, "."),
				Port:     entry.Port,
			}
			protocolMatches := false
			for _, value := range entry.Text {
				if value == ProtocolTXT { protocolMatches = true }
				if key, val, found := strings.Cut(value, "="); found && key == "cluster_id" {
					candidate.ClusterID = val
				}
			}
			if !protocolMatches { continue }
			for _, address := range entry.AddrIPv4 {
				if IsPrivateAddress(address.String()) { candidate.Addresses = append(candidate.Addresses, address.String()) }
			}
			for _, address := range entry.AddrIPv6 {
				if IsPrivateAddress(address.String()) { candidate.Addresses = append(candidate.Addresses, address.String()) }
			}
			if len(candidate.Addresses) == 0 { continue }
			key := candidate.HostName + ":" + fmt.Sprint(candidate.Port)
			if existing, ok := byKey[key]; ok {
				candidate.Addresses = append(candidate.Addresses, existing.Addresses...)
			}
			byKey[key] = candidate
		}
	}
}

// IsPrivateAddress is a presentation helper, not an authorization check.
func IsPrivateAddress(raw string) bool {
	ip := net.ParseIP(raw)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

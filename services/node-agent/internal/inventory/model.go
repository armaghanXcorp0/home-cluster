package inventory

import "time"

// HostInventory contains only host facts collected by the current MVP probe.
// Fields are added only when a platform collector can provide real values.
type HostInventory struct {
	Hostname          string    `json:"hostname"`
	OperatingSystem   string    `json:"operating_system"`
	Architecture      string    `json:"architecture"`
	LogicalProcessors int       `json:"logical_processors"`
	CollectedAtUTC    time.Time `json:"collected_at_utc"`
}

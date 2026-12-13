package resources

import "time"

// Snapshot contains live measurements from one computer. It is never a
// cluster-wide aggregate; every number belongs to the local host.
type Snapshot struct {
	CollectedAtUTC time.Time      `json:"collected_at_utc"`
	CPU            CPUStats       `json:"cpu"`
	Memory         MemoryStats    `json:"memory"`
	Disks          []DiskStats    `json:"disks,omitempty"`
	Network        *NetworkStats  `json:"network,omitempty"`
	GPUs           []GPUDevice    `json:"gpus,omitempty"`
	Warnings       []string       `json:"warnings,omitempty"`
}

// GPUDevice describes a detected graphics adapter. VRAM and driver fields are
// omitted when the operating system does not expose a reliable value.
type GPUDevice struct {
	Name            string `json:"name"`
	Vendor          string `json:"vendor"`
	DeviceID        string `json:"device_id,omitempty"`
	BusID           string `json:"bus_id,omitempty"`
	Driver          string `json:"driver,omitempty"`
	DriverVersion   string `json:"driver_version,omitempty"`
	VRAMTotalBytes     uint64   `json:"vram_total_bytes,omitempty"`
	VRAMUsedBytes      *uint64  `json:"vram_used_bytes,omitempty"`
	UtilizationPercent *float64 `json:"utilization_percent,omitempty"`
	TemperatureCelsius *float64 `json:"temperature_celsius,omitempty"`
	DetectionSource    string   `json:"detection_source"`
}

type CPUStats struct {
	UtilizationPercent float64 `json:"utilization_percent"`
	LogicalProcessors  int     `json:"logical_processors"`
}

type MemoryStats struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

type DiskStats struct {
	Name           string  `json:"name"`
	MountPoint     string  `json:"mount_point"`
	Filesystem     string  `json:"filesystem,omitempty"`
	TotalBytes     uint64  `json:"total_bytes"`
	FreeBytes      uint64  `json:"free_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

type NetworkStats struct {
	Available       bool   `json:"available"`
	InterfaceCount  int    `json:"interface_count"`
	ReceivedBytes   uint64 `json:"received_bytes"`
	SentBytes       uint64 `json:"sent_bytes"`
}

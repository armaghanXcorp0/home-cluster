package resources

import (
	"testing"
	"time"
)

func TestParseLSPCIOutputFindsDisplayAdapters(t *testing.T) {
	output := `0000:00:02.0 VGA compatible controller [0300]: Intel Corporation HD Graphics 4600 [8086:0416] (rev 06)
0000:01:00.0 3D controller [0302]: NVIDIA Corporation GK208M [GeForce GT 730M] [10de:1290] (rev a1)
0000:02:00.0 Ethernet controller [0200]: Realtek Semiconductor Co., Ltd. Device [10ec:8168]`
	got := parseLSPCIOutput(output)
	if len(got) != 2 { t.Fatalf("detected %d adapters, want 2: %+v", len(got), got) }
	if got[0].Vendor != "Intel" || got[0].DeviceID != "8086:0416" { t.Fatalf("unexpected first adapter: %+v", got[0]) }
	if got[1].Vendor != "NVIDIA" || got[1].Name != "NVIDIA Corporation GK208M [GeForce GT 730M]" || got[1].BusID != "0000:01:00.0" { t.Fatalf("unexpected second adapter: %+v", got[1]) }
}

func TestParseWindowsGPUOutputExtractsPCIIdentity(t *testing.T) {
	output := "AMD Radeon RX 5500 XT|PCI\\VEN_1002&DEV_7340&SUBSYS_...|31.0.2.1234\nIntel(R) UHD Graphics|PCI\\VEN_8086&DEV_9A49&SUBSYS_...|31.0.101.1"
	got := parseWindowsGPUOutput(output)
	if len(got) != 2 { t.Fatalf("detected %d adapters, want 2: %+v", len(got), got) }
	if got[0].Vendor != "AMD" || got[0].DeviceID != "1002:7340" || got[0].DriverVersion != "31.0.2.1234" { t.Fatalf("unexpected AMD adapter: %+v", got[0]) }
	if got[1].Vendor != "Intel" || got[1].DeviceID != "8086:9a49" { t.Fatalf("unexpected Intel adapter: %+v", got[1]) }
}

func TestParseNvidiaSMIOutputIncludesReliableVRAMAndDriver(t *testing.T) {
	got := parseNvidiaSMIOutput("GeForce GTX 1080, 00000000:01:00.0, 8192, 2048, 555.42.02, 73, 62\n")
	if len(got) != 1 { t.Fatalf("detected %d NVIDIA adapters, want 1", len(got)) }
	device := got[0]
	if device.Vendor != "NVIDIA" || device.VRAMTotalBytes != 8*1024*1024*1024 || device.DriverVersion != "555.42.02" { t.Fatalf("unexpected NVIDIA adapter: %+v", device) }
	if device.VRAMUsedBytes == nil || *device.VRAMUsedBytes != 2*1024*1024*1024 { t.Fatalf("VRAM used was not parsed: %+v", device) }
	if device.UtilizationPercent == nil || *device.UtilizationPercent != 73 { t.Fatalf("GPU utilization was not parsed: %+v", device) }
	if device.TemperatureCelsius == nil || *device.TemperatureCelsius != 62 { t.Fatalf("GPU temperature was not parsed: %+v", device) }
}

func TestParseGPUPercentAndTemperatureRejectNonFiniteValues(t *testing.T) {
	for _, raw := range []string{"NaN", "+Inf", "-Inf"} {
		if _, ok := parseGPUPercent(raw); ok { t.Fatalf("GPU percentage %q must be rejected", raw) }
		if _, ok := parseGPUTemperature(raw); ok { t.Fatalf("GPU temperature %q must be rejected", raw) }
	}
}

func TestParseNvidiaSMIOutputOmitsUnavailableMetrics(t *testing.T) {
	got := parseNvidiaSMIOutput("GeForce GTX 1080, 00000000:01:00.0, 8192, N/A, 555.42.02, N/A, N/A\n")
	if len(got) != 1 { t.Fatalf("detected %d NVIDIA adapters, want 1", len(got)) }
	if got[0].VRAMTotalBytes == 0 || got[0].VRAMUsedBytes != nil || got[0].UtilizationPercent != nil || got[0].TemperatureCelsius != nil {
		t.Fatalf("unknown metrics should be omitted, got %+v", got[0])
	}
}

func TestMergeNvidiaInventoryPrefersNvidiaSMIEnrichment(t *testing.T) {
	base := []GPUDevice{{Name:"NVIDIA adapter", Vendor:"NVIDIA"}, {Name:"AMD adapter", Vendor:"AMD"}}
	nvidia := []GPUDevice{{Name:"GeForce RTX", Vendor:"NVIDIA", VRAMTotalBytes:16}}
	got := mergeNvidiaInventory(base, nvidia)
	if len(got) != 2 { t.Fatalf("merged %d adapters, want 2: %+v", len(got), got) }
	for _, device := range got { if device.Vendor == "NVIDIA" && device.Name != "GeForce RTX" { t.Fatalf("base NVIDIA result was not replaced: %+v", device) } }
}

func TestValidateSnapshotRejectsInvalidGPUMetrics(t *testing.T) {
	base := Snapshot{CollectedAtUTC:time.Now().UTC(), CPU:CPUStats{UtilizationPercent:12, LogicalProcessors:4}, Memory:MemoryStats{TotalBytes:100, AvailableBytes:40, UsedBytes:60, UsedPercent:60}}
	badUtil := 101.0
	base.GPUs = []GPUDevice{{Name:"GPU", Vendor:"NVIDIA", VRAMTotalBytes:1024, UtilizationPercent:&badUtil, DetectionSource:"nvidia-smi"}}
	if err := ValidateSnapshotValues(base); err == nil { t.Fatal("GPU utilization above 100 percent must be rejected") }
	badTemp := 151.0
	base.GPUs = []GPUDevice{{Name:"GPU", Vendor:"NVIDIA", VRAMTotalBytes:1024, TemperatureCelsius:&badTemp, DetectionSource:"nvidia-smi"}}
	if err := ValidateSnapshotValues(base); err == nil { t.Fatal("unreasonable GPU temperature must be rejected") }
}

func TestValidateSnapshotGPUFields(t *testing.T) {
	base := Snapshot{CollectedAtUTC:time.Now().UTC(), CPU:CPUStats{UtilizationPercent:12, LogicalProcessors:4}, Memory:MemoryStats{TotalBytes:100, AvailableBytes:40, UsedBytes:60, UsedPercent:60}}
	valid := base
	valid.GPUs = []GPUDevice{{Name:"Radeon RX 5500 XT", Vendor:"AMD", DeviceID:"1002:7340", DetectionSource:"windows-wmi"}}
	if err := ValidateSnapshotValues(valid); err != nil { t.Fatalf("valid GPU inventory rejected: %v", err) }
	invalid := base
	invalid.GPUs = []GPUDevice{{Name:"", Vendor:"AMD", DetectionSource:"lspci"}}
	if err := ValidateSnapshotValues(invalid); err == nil { t.Fatal("GPU with missing name must be rejected") }
}

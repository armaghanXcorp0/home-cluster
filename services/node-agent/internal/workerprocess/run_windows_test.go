//go:build windows

package workerprocess

import (
	"syscall"
	"testing"
	"unsafe"
)

func TestCalculateWindowsCPURate(t *testing.T) {
	cases := []struct {
		workers int
		logical int
		want    uint32
	}{
		{workers: 1, logical: 8, want: 1250},
		{workers: 2, logical: 8, want: 2500},
		{workers: 8, logical: 8, want: 10000},
		{workers: 64, logical: 8, want: 10000},
		{workers: 1, logical: 0, want: 10000},
	}
	for _, test := range cases {
		if got := calculateWindowsCPURate(test.workers, test.logical); got != test.want {
			t.Fatalf("calculateWindowsCPURate(%d, %d) = %d, want %d", test.workers, test.logical, got, test.want)
		}
	}
}

func TestWindowsJobObjectAcceptsCPUAndMemoryLimits(t *testing.T) {
	job, _, callErr := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		t.Fatalf("CreateJobObjectW failed: %v", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(job))

	limits := jobObjectExtendedLimitInformation{
		BasicLimitInformation: jobObjectBasicLimitInformation{
			LimitFlags: jobObjectLimitActiveProcess | jobObjectLimitProcessMemory | jobObjectLimitKillOnJobClose,
			ActiveProcessLimit: 1,
		},
		ProcessMemoryLimit: 128 << 20,
	}
	if err := setJobInformation(job, jobInfoExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		t.Fatalf("could not apply Job Object process-memory limit: %v", err)
	}
	cpu := jobObjectCPURateControlInformation{
		ControlFlags: jobObjectCPURateControlEnable | jobObjectCPURateControlHardCap,
		CPURate: 2500,
	}
	if err := setJobInformation(job, jobInfoCPURateControlInformation, unsafe.Pointer(&cpu), unsafe.Sizeof(cpu)); err != nil {
		t.Fatalf("could not apply Job Object CPU hard cap: %v", err)
	}
}

func TestPlatformAvailabilityProbesJobObjectLimits(t *testing.T) {
	availability := Availability()
	if availability.Backend != "Windows Job Object" {
		t.Fatalf("unexpected resource backend: %+v", availability)
	}
	if !availability.Available {
		t.Fatalf("Windows runner should support Job Object CPU and memory limits: %s", availability.Note)
	}
}

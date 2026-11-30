package runner

import (
	"strings"
	"testing"
)

// The Docker half of the device table in docs/profiles.md.
func TestBuildDeviceConfig(t *testing.T) {
	t.Parallel()

	requests, mappings := buildDeviceConfig([]string{"gpu", "gpu:2", "/dev/ttyUSB0", "bogus"})

	if len(requests) != 2 {
		t.Fatalf("device requests = %d, want 2", len(requests))
	}
	if r := requests[0]; r.Driver != "nvidia" || r.Count != -1 || r.Capabilities[0][0] != "gpu" {
		t.Errorf(`"gpu" = %+v, want every nvidia GPU`, r)
	}
	if r := requests[1]; r.Count != 2 {
		t.Errorf(`"gpu:2" count = %d, want 2`, r.Count)
	}
	if len(mappings) != 1 || mappings[0].PathOnHost != "/dev/ttyUSB0" || mappings[0].PathInContainer != "/dev/ttyUSB0" || mappings[0].CgroupPermissions != "rwm" {
		t.Errorf("device mappings = %+v, want /dev/ttyUSB0 passed through rwm", mappings)
	}

	if r, m := buildDeviceConfig(nil); r != nil || m != nil {
		t.Errorf("no devices must add nothing, got %v %v", r, m)
	}
}

// Unset, no device is allowed: a profile is editable by any signed-in user,
// and devices: ["/dev/sda"] must not reach a real host device until an
// operator opts a device in.
func TestCheckDevicesAllowedDeniesByDefault(t *testing.T) {
	if err := checkDevicesAllowed("peek", []string{"/dev/sda"}, nil, "BABELSUITE_LOCAL_DEVICES"); err == nil {
		t.Fatal("an empty allow list must refuse every device")
	}
}

func TestCheckDevicesAllowedMatchesACountToThePlainEntry(t *testing.T) {
	if err := checkDevicesAllowed("train", []string{"gpu:2"}, []string{"gpu"}, "BABELSUITE_LOCAL_DEVICES"); err != nil {
		t.Fatalf("gpu:2 should match an allow list naming gpu: %v", err)
	}
}

func TestCheckDevicesAllowedNamesTheDeviceAndTheSetting(t *testing.T) {
	err := checkDevicesAllowed("peek", []string{"/dev/sda"}, []string{"gpu"}, "BABELSUITE_LOCAL_DEVICES")
	if err == nil {
		t.Fatal("an undeclared device must be refused")
	}
	if got := err.Error(); !strings.Contains(got, "/dev/sda") || !strings.Contains(got, "BABELSUITE_LOCAL_DEVICES") {
		t.Fatalf("error %q does not name the device and the setting", got)
	}
}

func TestLocalDeviceAllowListPrefersAgentDevicesWhenSet(t *testing.T) {
	t.Setenv("AGENT_DEVICES", "gpu")
	t.Setenv("BABELSUITE_LOCAL_DEVICES", "/dev/ttyUSB0")
	devices, setting := localDeviceAllowList()
	if setting != "AGENT_DEVICES" || len(devices) != 1 || devices[0] != "gpu" {
		t.Fatalf("localDeviceAllowList() = %v, %q, want [gpu], AGENT_DEVICES", devices, setting)
	}
}

func TestLocalDeviceAllowListFallsBackToBabelsuiteLocalDevices(t *testing.T) {
	t.Setenv("AGENT_DEVICES", "")
	t.Setenv("BABELSUITE_LOCAL_DEVICES", "/dev/ttyUSB0")
	devices, setting := localDeviceAllowList()
	if setting != "BABELSUITE_LOCAL_DEVICES" || len(devices) != 1 || devices[0] != "/dev/ttyUSB0" {
		t.Fatalf("localDeviceAllowList() = %v, %q, want [/dev/ttyUSB0], BABELSUITE_LOCAL_DEVICES", devices, setting)
	}
}

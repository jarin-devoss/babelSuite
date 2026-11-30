package agent

import (
	"reflect"
	"testing"
)

func TestParseDeviceListTrimsAndDropsEmpties(t *testing.T) {
	got := ParseDeviceList(" gpu, /dev/ttyUSB0 ,, ")
	want := []string{"gpu", "/dev/ttyUSB0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseDeviceList = %v, want %v", got, want)
	}
}

func TestDeviceCapabilitiesPrefixesAndCollapsesCount(t *testing.T) {
	got := DeviceCapabilities([]string{"gpu", "/dev/ttyUSB0"})
	want := []string{"device:gpu", "device:/dev/ttyUSB0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DeviceCapabilities = %v, want %v", got, want)
	}
}

func TestAgentHasDevicesMatchesCountToPlainCapability(t *testing.T) {
	have := DeviceCapabilities([]string{"gpu"})
	if !agentHasDevices(have, []string{"gpu:4"}) {
		t.Fatal("gpu:4 should match a plain gpu capability")
	}
	if agentHasDevices(have, []string{"/dev/ttyUSB0"}) {
		t.Fatal("an undeclared device should not match")
	}
}

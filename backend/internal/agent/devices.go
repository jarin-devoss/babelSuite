package agent

import "strings"

// deviceCapability marks a capability as hardware the agent has, kept apart
// from its step-kind capabilities ("service", "task", ...) so a step's
// device never matches on a word that happens to coincide.
const deviceCapability = "device:"

// ParseDeviceList splits an operator's comma list (AGENT_DEVICES=gpu,/dev/ttyUSB0)
// into the device names it names.
func ParseDeviceList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if d := strings.TrimSpace(part); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// deviceBaseName strips a step's device count ("gpu:2") so a device is
// declared, matched and allow-listed once regardless of how many a step asks
// for.
func deviceBaseName(d string) string {
	if d == "gpu" || strings.HasPrefix(d, "gpu:") {
		return "gpu"
	}
	return d
}

// DeviceCapabilities turns the devices AGENT_DEVICES names into the
// capabilities this agent registers.
func DeviceCapabilities(devices []string) []string {
	caps := make([]string, 0, len(devices))
	for _, d := range devices {
		caps = append(caps, deviceCapability+deviceBaseName(d))
	}
	return caps
}

// agentHasDevices reports whether a registration's capabilities declare
// every device a step asks for.
func agentHasDevices(capabilities []string, devices []string) bool {
	have := make(map[string]struct{}, len(capabilities))
	for _, c := range capabilities {
		have[c] = struct{}{}
	}
	for _, d := range devices {
		if _, ok := have[deviceCapability+deviceBaseName(d)]; !ok {
			return false
		}
	}
	return true
}

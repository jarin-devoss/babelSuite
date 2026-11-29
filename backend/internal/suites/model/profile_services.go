package model

import (
	"fmt"
	"slices"
	"strings"
)

// RunsContainer reports whether a step of this kind starts a container of its
// own. A profile's services.<step> settings (env, devices, memory, cpu) apply to
// that container, so on any other step they would do nothing.
func RunsContainer(kind string) bool {
	switch kind {
	case NodeKindService, NodeKindTask, NodeKindTest:
		return true
	}
	return false
}

// CheckProfileServices refuses a name under a profile's services: that names no
// step with a container, which a misspelling or a renamed step leaves behind and
// nothing would otherwise report. A step is named by its id or its name.
func CheckProfileServices(profile string, names []string, nodes []TopologyNode) error {
	kinds := make(map[string]string, 2*len(nodes))
	var containers []string
	for _, node := range nodes {
		kinds[node.ID] = node.Kind
		kinds[node.Name] = node.Kind
		if RunsContainer(node.Kind) {
			containers = append(containers, node.Name)
		}
	}

	sorted := slices.Clone(names)
	slices.Sort(sorted)
	for _, name := range sorted {
		kind, found := kinds[name]
		switch {
		case !found:
			return fmt.Errorf("profile %s: services.%s names no step that runs a container; those are: %s", profile, name, strings.Join(containers, ", "))
		case !RunsContainer(kind):
			return fmt.Errorf("profile %s: services.%s is a %s step, which starts no container, so the setting would not be used", profile, name, kind)
		}
	}
	return nil
}

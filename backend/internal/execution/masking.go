package execution

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// maskedSecret replaces a secret value wherever a run records text.
const maskedSecret = "********"

// A shorter value is left alone: masking it would blank ordinary words, and
// hide nothing worth hiding.
const minMaskedSecret = 4

// secretMasker hides a run's secret values. A nil one changes nothing.
type secretMasker struct{ replacer *strings.Replacer }

// newSecretMasker masks each value, and each line of a value with several, since
// output reaches the run one line at a time.
func newSecretMasker(values []string) *secretMasker {
	var parts []string
	for _, value := range values {
		for _, line := range strings.Split(value, "\n") {
			if line = strings.TrimSuffix(line, "\r"); len(strings.TrimSpace(line)) >= minMaskedSecret {
				parts = append(parts, line)
			}
		}
	}
	if len(parts) == 0 {
		return nil
	}
	// The longest first, so a secret that contains another is hidden whole.
	slices.SortFunc(parts, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	parts = slices.Compact(parts)
	pairs := make([]string, 0, 2*len(parts))
	for _, part := range parts {
		pairs = append(pairs, part, maskedSecret)
	}
	return &secretMasker{replacer: strings.NewReplacer(pairs...)}
}

func (m *secretMasker) mask(text string) string {
	if m == nil {
		return text
	}
	return m.replacer.Replace(text)
}

// maskError is err, or a copy of its message without the secrets.
func (m *secretMasker) maskError(err error) error {
	if m == nil || err == nil {
		return err
	}
	if masked := m.mask(err.Error()); masked != err.Error() {
		return errors.New(masked)
	}
	return err
}

// maskSuite hides the values that resolving the suite for this run put into the
// view of it: a step's environment, headers, commands and options, and a
// dependency's inputs. Source files are left as written.
func (m *secretMasker) maskSuite(suite *ExecutionSuite) {
	if m == nil {
		return
	}
	for index := range suite.Topology {
		suite.Topology[index] = maskStrings(m, suite.Topology[index])
	}
	for index := range suite.ResolvedDependencies {
		inputs := suite.ResolvedDependencies[index].Inputs
		for key, value := range inputs {
			inputs[key] = m.mask(value)
		}
	}
}

// maskStrings masks every string in a topology node, however deeply it sits.
func maskStrings(m *secretMasker, node topologyNode) topologyNode {
	data, err := json.Marshal(node)
	if err != nil {
		return node
	}
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		return node
	}
	if data, err = json.Marshal(maskTree(m, tree)); err != nil {
		return node
	}
	var masked topologyNode
	if err := json.Unmarshal(data, &masked); err != nil {
		return node
	}
	masked.Order = node.Order // not part of the JSON
	return masked
}

func maskTree(m *secretMasker, value any) any {
	switch typed := value.(type) {
	case string:
		return m.mask(typed)
	case []any:
		for index := range typed {
			typed[index] = maskTree(m, typed[index])
		}
	case map[string]any:
		for key := range typed {
			typed[key] = maskTree(m, typed[key])
		}
	}
	return value
}

// maskerFor is the masker of a run, or nil.
func (s *Service) maskerFor(executionID string) *secretMasker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item := s.executions[executionID]; item != nil {
		return item.masker
	}
	return nil
}

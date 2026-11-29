package eval

import (
	"fmt"

	"github.com/babelsuite/babelsuite/internal/suites/model"
)

// checkReportFormats refuses a format on a traffic or security export. Those
// steps run in the control plane and export their own JSON report, so reading it
// as a test or coverage report could only ever fail.
func checkReportFormats(nodes []*starlarkNode) error {
	for _, node := range nodes {
		if node.kind != "traffic" && node.kind != model.NodeKindSecurity {
			continue
		}
		run, ok := node.spec.(runner)
		if !ok {
			continue
		}
		for _, export := range run.runPart().exports {
			if export.Format != "" {
				return fmt.Errorf("%s(%s): its report is JSON, so an export takes no format; leave format %q out", node.variant, node.id, export.Format)
			}
		}
	}
	return nil
}

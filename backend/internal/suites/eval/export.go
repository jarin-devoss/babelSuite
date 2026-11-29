package eval

import (
	"fmt"
	"strings"

	"github.com/babelsuite/babelsuite/internal/suites/model"
	"go.starlark.net/starlark"
)

// exportMethod is the method a step that runs something has:
//
//	test.run(...) \
//	  .export("reports/junit.xml", format="junit", on="always")
//
// One call declares one report. It returns the step, so calls chain and the
// variable still holds the step.
const exportMethod = "export"

// exportParams are the arguments of .export(), in positional order. A trailing
// "?" marks an optional one.
var exportParams = [...]string{"path", "name?", "on?", "format?", "enforce?"}

// noSuchExport is why a step that runs nothing has no .export().
func (n *starlarkNode) noSuchExport() error {
	return starlark.NoSuchAttrError(fmt.Sprintf("%s: has no .export(); only a step that runs something exports a file", n.variant))
}

func (n *starlarkNode) exportBuiltin() starlark.Value {
	return starlark.NewBuiltin(exportMethod, n.export).BindReceiver(n)
}

func (n *starlarkNode) export(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	call := n.variant
	if n.name != "" {
		call += "(" + n.name + ")"
	}
	call += "." + exportMethod

	run, ok := n.spec.(runner)
	if !ok {
		return nil, n.noSuchExport()
	}
	if n.frozen {
		return nil, fmt.Errorf("%s: this step was created while a module loaded and cannot be changed; call .export() inside the module", call)
	}

	var (
		path, name, on, format string
		enforce                starlark.Value
	)
	if err := starlark.UnpackArgs(call, args, kwargs,
		exportParams[0], &path,
		exportParams[1], &name,
		exportParams[2], &on,
		exportParams[3], &format,
		exportParams[4], &enforce,
	); err != nil {
		return nil, err
	}

	export, err := newArtifactExport(call, path, name, on, format, enforce)
	if err != nil {
		return nil, err
	}
	part := run.runPart()
	part.exports = append(part.exports, export)
	return n, nil
}

// newArtifactExport checks one declared report. enforce is nil when the call
// did not give it.
func newArtifactExport(call, path, name, on, format string, enforce starlark.Value) (model.ArtifactExport, error) {
	export := model.ArtifactExport{
		Path:   strings.TrimSpace(path),
		Name:   strings.TrimSpace(name),
		On:     strings.TrimSpace(on),
		Format: strings.ToLower(strings.TrimSpace(format)),
	}
	if export.Path == "" {
		return export, fmt.Errorf("%s: a path is required", call)
	}
	switch export.Format {
	case "", "junit", "ctrf", "cobertura":
	default:
		return export, fmt.Errorf("%s: format %q is not supported; use junit, ctrf or cobertura", call, export.Format)
	}
	if enforce != nil {
		b, ok := enforce.(starlark.Bool)
		if !ok {
			return export, fmt.Errorf("%s: enforce must be True or False", call)
		}
		if export.Format != "junit" && export.Format != "ctrf" {
			return export, fmt.Errorf("%s: enforce applies only to a junit or ctrf export", call)
		}
		export.NotEnforced = !bool(b)
	}
	switch export.On {
	case "", "success":
		export.On = "success"
	case "failure", "always":
	default:
		return export, fmt.Errorf("%s: unsupported trigger %q; use success, failure or always", call, export.On)
	}
	return export, nil
}

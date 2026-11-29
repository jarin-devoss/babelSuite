package apisix

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// ExecutionHeader names the run a mock request belongs to. The gateway that
// serves one run sets it, because the engine cannot know that gateway's address
// on the run's network, which is how it tells runs apart otherwise.
const ExecutionHeader = "X-Babelsuite-Execution"

// RenderMockGateway is the routes of a gateway that only answers the suite's
// mocks, for one run, on another host than the control plane's. It has no
// traffic, security, plugin or publishing route: those act on their caller's
// behalf and check nobody, and nothing but the run's steps should reach even
// the mocks.
func RenderMockGateway(suite SuiteConfig, executionID string) string {
	suite.CustomPlugins = nil
	suite.Harden = false

	routes := buildRoutes(suite)
	for index := range routes {
		stampExecution(routes[index].Plugins, executionID)
	}
	streams := streamRoutes(suite)
	for index := range streams {
		for _, conf := range streams[index].Plugins {
			if settings, ok := conf.(map[string]any); ok {
				settings["execution"] = executionID
			}
		}
	}

	var plugins []pluginSpec
	for _, plugin := range buildPluginCatalog(suite) {
		switch plugin.Name {
		case TrafficCannonPluginName, AttackScannerPluginName, AsyncMockPluginName:
		default:
			plugins = append(plugins, plugin)
		}
	}

	body, err := yaml.Marshal(routeDocument{
		Deployment:   deploymentBlock{Role: "data_plane", RoleDataPlane: deploymentDataPlane{ConfigProvider: "yaml"}},
		Plugins:      plugins,
		Routes:       routes,
		StreamRoutes: streams,
	})
	if err != nil {
		return "deployment:\n  role: data_plane\n  role_data_plane:\n    config_provider: yaml\nroutes: []\n#END\n"
	}
	return strings.TrimRight(string(body), "\n") + "\n#END\n"
}

// stampExecution makes a mock route tell the engine which run it serves, both
// where a Lua plugin calls the engine and where the route is proxied to it.
func stampExecution(plugins map[string]any, executionID string) {
	if settings, ok := plugins[MockPluginName].(map[string]any); ok {
		settings["execution"] = executionID
	}
	rewrite, ok := plugins["proxy-rewrite"].(map[string]any)
	if !ok {
		return
	}
	headers, ok := rewrite["headers"].(map[string]any)
	if !ok {
		return
	}
	if set, ok := headers["set"].(map[string]string); ok {
		set[ExecutionHeader] = executionID
	}
}

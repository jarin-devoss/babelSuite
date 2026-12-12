package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func mockGatewayName(executionID string) string {
	return "babel-mocks-" + sanitizeID(executionID)
}

// mockGatewayDir holds the files one run's mock gateway mounts. It is not under
// the run's workspace, which the steps can write to.
func mockGatewayDir(executionID string) string {
	return filepath.Join(os.TempDir(), "babel-sidecar", "run-"+sanitizeID(executionID))
}

// StartMockGateway runs the gateway that serves a run's mocks on this host. It
// joins the run's network, where steps reach it as GatewayAlias and by the mock
// host names, and publishes no port. engineAddr and grpcAddr are where it
// calls for an answer — the control plane's engine directly, or, on a remote
// agent, that agent's own relay — and token is what it presents there.
// Calling it again while it runs does nothing, and RemoveExecutionNetwork
// removes it.
func StartMockGateway(ctx context.Context, executionID string, gateway agent.MockGateway, engineAddr, grpcAddr, token string) error {
	cli, ok := sharedDockerClient()
	if !ok {
		return errors.New("docker is not available")
	}
	name := mockGatewayName(executionID)
	unlock := lockSidecarStart(name)
	defer unlock()

	if inspected, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{}); err == nil {
		if info := inspected.Container; info.State != nil && info.State.Running {
			return nil
		}
		cli.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true}) //nolint:errcheck
	}

	gatewayImage := gateway.Image
	if gatewayImage == "" {
		gatewayImage = apisix.DefaultSidecarImage
	}
	warnUntestedSidecarImage(gatewayImage)
	mountPath := gateway.ConfigMountPath
	if mountPath == "" {
		mountPath = "/usr/local/apisix/conf/apisix.yaml"
	}

	confDir := filepath.Join(mockGatewayDir(executionID), "conf")
	luaDir := filepath.Join(mockGatewayDir(executionID), "plugins")
	writeFiles := func() error {
		return writeSidecarFiles(confDir, luaDir, gateway.Config, gateway.Routes, nil)
	}
	if err := writeFiles(); err != nil {
		return err
	}

	config := &container.Config{
		Image: gatewayImage,
		Env: []string{
			"APISIX_STAND_ALONE=true",
			"BABELSUITE_ENGINE_ADDR=" + engineAddr,
			"BABELSUITE_ENGINE_GRPC_ADDR=" + grpcAddr,
			"BABELSUITE_MOCK_TOKEN=" + token,
		},
		Labels: managedLabels(executionID, map[string]string{
			"babelsuite.execution": executionID,
			"babelsuite.kind":      "mock-gateway",
		}),
		// No port is published, so readiness is asked of the container itself.
		// An image without bash is taken as ready once it runs.
		Healthcheck: &container.HealthConfig{
			Test:     []string{"CMD-SHELL", "if command -v bash >/dev/null; then exec bash -c 'exec 3<>/dev/tcp/127.0.0.1/9080'; fi"},
			Interval: 500 * time.Millisecond,
			Timeout:  2 * time.Second,
			Retries:  120,
		},
	}
	host := &container.HostConfig{
		ExtraHosts: []string{"host.docker.internal:host-gateway"},
		Binds: []string{
			filepath.Join(confDir, "config.yaml") + ":/usr/local/apisix/conf/config.yaml",
			filepath.Join(confDir, "apisix.yaml") + ":" + mountPath + ":ro",
			luaDir + ":" + apisix.LuaPluginMountPath + ":ro",
			filepath.Join(luaDir, apisix.StreamPluginDir) + ":" + apisix.StreamLuaMountPath + ":ro",
		},
	}

	createAndStart := func() error {
		created, err := cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: config, HostConfig: host, Name: name})
		if errdefs.IsNotFound(err) {
			pull, pullErr := cli.ImagePull(ctx, gatewayImage, client.ImagePullOptions{})
			if pullErr != nil {
				return fmt.Errorf("pull %s: %w", gatewayImage, pullErr)
			}
			io.Copy(io.Discard, pull) //nolint:errcheck
			pull.Close()
			created, err = cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: config, HostConfig: host, Name: name})
		}
		if err != nil {
			return fmt.Errorf("create the mock gateway: %w", err)
		}
		if _, err := cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
			cli.ContainerRemove(context.Background(), created.ID, client.ContainerRemoveOptions{Force: true}) //nolint:errcheck
			return fmt.Errorf("start the mock gateway: %w", err)
		}
		return nil
	}

	// A Docker that runs in a VM may not see the files just written yet; see
	// EnsureSuiteSidecar.
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if err = createAndStart(); err == nil || !isMountSourceError(err) {
			break
		}
		time.Sleep(2 * time.Second)
		if writeErr := writeFiles(); writeErr != nil {
			return writeErr
		}
	}
	if err != nil {
		return err
	}

	// The default network stays its route out, to the control plane.
	if _, err := cli.NetworkConnect(ctx, executionNetworkName(executionID), client.NetworkConnectOptions{
		Container: name,
		EndpointConfig: &network.EndpointSettings{
			GwPriority: -1,
			Aliases:    append([]string{GatewayAlias}, gateway.Aliases...),
		},
	}); err != nil {
		cli.ContainerRemove(context.Background(), name, client.ContainerRemoveOptions{Force: true}) //nolint:errcheck
		return fmt.Errorf("join the mock gateway to the run's network: %w", err)
	}

	if err := waitForHealthyGateway(ctx, cli, name, sidecarStartupWait); err != nil {
		cli.ContainerRemove(context.Background(), name, client.ContainerRemoveOptions{Force: true}) //nolint:errcheck
		return err
	}
	return nil
}

func waitForHealthyGateway(ctx context.Context, cli *client.Client, name string, within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		inspected, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		if err != nil {
			return fmt.Errorf("inspect the mock gateway: %w", err)
		}
		info := inspected.Container
		if info.State != nil {
			if !info.State.Running {
				return fmt.Errorf("the mock gateway stopped during startup (code %d)%s", info.State.ExitCode, sidecarLogTail(cli, name))
			}
			if info.State.Health != nil && info.State.Health.Status == container.Healthy {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the mock gateway did not start serving within %s%s", within, sidecarLogTail(cli, name))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

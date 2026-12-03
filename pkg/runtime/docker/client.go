package docker

import (
	"context"
	"fmt"

	"github.com/gridctl/gridctl/pkg/dockerclient"

	"github.com/docker/docker/client"
)

// NewDockerClient creates a new Docker client using environment defaults.
func NewDockerClient() (dockerclient.DockerClient, error) {
	cli, err := client.NewClientWithOpts(
		client.FromEnv,
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, fmt.Errorf("creating docker client: %w", err)
	}
	return cli, nil
}

// NewDockerClientWithHost creates a Docker client that connects to a specific socket.
func NewDockerClientWithHost(host string) (dockerclient.DockerClient, error) {
	cli, err := client.NewClientWithOpts(
		client.WithHost(host),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, fmt.Errorf("creating docker client: %w", err)
	}
	return cli, nil
}

// Ping checks whether the container runtime answers. The same call serves
// clients built by runtime detection and clients built from environment
// defaults, so the error does not claim that this endpoint was detected.
func Ping(ctx context.Context, cli dockerclient.DockerClient) error {
	_, err := cli.Ping(ctx)
	if err != nil {
		return fmt.Errorf("container runtime not accessible: %w\n(run 'gridctl info' to check which container runtimes and sockets gridctl can find, and select one with --runtime, GRIDCTL_RUNTIME, or DOCKER_HOST)", err)
	}
	return nil
}

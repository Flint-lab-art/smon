package dockerutil

import (
	"context"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
)

// New 构造 Docker client（走 unix socket，自动读 DOCKER_HOST / 默认 /var/run/docker.sock）。
// TODO(codex): 实现。client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())。
func New() (*client.Client, error) {
	return client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
}

// InspectHealth 返回容器健康状态和是否 running。
// TODO(codex): 实现。ContainerInspect → State.Health.Status（可能 nil）、State.Running。
func InspectHealth(ctx context.Context, c *client.Client, name string) (health string, running bool, err error) {
	info, err := c.ContainerInspect(ctx, name)
	if err != nil {
		return "", false, err
	}
	if info.State == nil {
		return "", false, nil
	}
	if info.State.Health != nil {
		health = info.State.Health.Status
	}
	return health, info.State.Running, nil
}

// StopContainer 停容器，忽略 NotFound。
// TODO(codex): 实现。ContainerStop，timeout 秒指针。
func StopContainer(ctx context.Context, c *client.Client, name string, timeoutSec int) error {
	if timeoutSec < 0 {
		timeoutSec = 0
	}
	timeout := timeoutSec
	err := c.ContainerStop(ctx, name, container.StopOptions{Timeout: &timeout})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// StartContainer 启容器，忽略 AlreadyRunning。
// TODO(codex): 实现。ContainerStart。
func StartContainer(ctx context.Context, c *client.Client, name string) error {
	err := c.ContainerStart(ctx, name, container.StartOptions{})
	if errdefs.IsNotFound(err) {
		return err
	}
	if errdefs.IsConflict(err) {
		return nil
	}
	return err
}

// ListRunning 返回所有 running 容器名。
// TODO(codex): 实现。ContainerList(All:false)。
func ListRunning(ctx context.Context, c *client.Client) ([]string, error) {
	items, err := c.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		if len(item.Names) > 0 {
			name := item.Names[0]
			if len(name) > 0 && name[0] == '/' {
				name = name[1:]
			}
			names = append(names, name)
		}
	}
	return names, nil
}

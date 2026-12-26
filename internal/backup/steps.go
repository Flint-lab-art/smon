package backup

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/klauspost/compress/zstd"
	"smon/internal/config"
)

type Step interface {
	Run(context.Context, config.BackupJob, string) (string, int64, error)
}
type PreStopStep interface {
	RunBeforeStop(context.Context, *client.Client, config.BackupJob, string) (string, int64, error)
}
type volumeStep struct{ s config.BackupStep }
type execStep struct{ s config.BackupStep }
type commandStep struct{ s config.BackupStep }

func NewStep(s config.BackupStep) (Step, error) {
	switch s.Type {
	case "volume":
		return &volumeStep{s}, nil
	case "exec_before_stop":
		return &execStep{s}, nil
	case "command":
		return &commandStep{s}, nil
	default:
		return nil, fmt.Errorf("unsupported backup step type %q", s.Type)
	}
}
func (v *volumeStep) Run(ctx context.Context, j config.BackupJob, out string) (string, int64, error) {
	if v.s.Name == "" {
		return "", 0, fmt.Errorf("volume name is required")
	}
	return compressCommand(exec.CommandContext(ctx, "tar", "-C", filepath.Join("/var/lib/docker/volumes", v.s.Name, "_data"), "."), j, out)
}
func (v *commandStep) Run(ctx context.Context, j config.BackupJob, out string) (string, int64, error) {
	if len(v.s.Cmd) == 0 {
		return "", 0, fmt.Errorf("command is empty")
	}
	return compressCommand(exec.CommandContext(ctx, v.s.Cmd[0], v.s.Cmd[1:]...), j, out)
}
func (v *execStep) Run(context.Context, config.BackupJob, string) (string, int64, error) {
	return "", 0, fmt.Errorf("exec_before_stop must run before containers stop")
}
func (v *execStep) RunBeforeStop(ctx context.Context, c *client.Client, j config.BackupJob, out string) (string, int64, error) {
	if v.s.Container == "" || len(v.s.Cmd) == 0 {
		return "", 0, fmt.Errorf("exec_before_stop requires container and command")
	}
	resp, err := c.ContainerExecCreate(ctx, v.s.Container, container.ExecOptions{Cmd: v.s.Cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return "", 0, err
	}
	attached, err := c.ContainerExecAttach(ctx, resp.ID, container.ExecAttachOptions{})
	if err != nil {
		return "", 0, err
	}
	defer attached.Close()
	path, size, err := writeCompressed(attached.Reader, j, out)
	if err != nil {
		return "", 0, err
	}
	inspect, err := c.ContainerExecInspect(ctx, resp.ID)
	if err != nil {
		return "", 0, err
	}
	if inspect.ExitCode != 0 {
		return "", 0, fmt.Errorf("container command exited %d", inspect.ExitCode)
	}
	return path, size, nil
}
func compressCommand(cmd *exec.Cmd, j config.BackupJob, out string) (string, int64, error) {
	if err := os.MkdirAll(filepath.Dir(out), 0750); err != nil {
		return "", 0, err
	}
	ext := ".zst"
	if j.Destination.Compress == "gzip" {
		ext = ".gz"
	}
	tmp := out + ext + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", 0, err
	}
	defer func() {
		_ = f.Close()
		if _, statErr := os.Stat(tmp); statErr == nil {
			_ = os.Remove(tmp)
		}
	}()
	var w io.Writer = f
	var closeFn func() error
	switch j.Destination.Compress {
	case "", "zstd":
		z, e := zstd.NewWriter(f)
		if e != nil {
			return "", 0, e
		}
		w = z
		closeFn = z.Close
	case "gzip":
		z := gzip.NewWriter(f)
		w = z
		closeFn = z.Close
	default:
		return "", 0, fmt.Errorf("unsupported compression %q", j.Destination.Compress)
	}
	cmd.Stdout = w
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		_ = closeFn()
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("backup command: %w: %s", err, stderr.String())
	}
	if err = closeFn(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	return finishCompressed(f, tmp, out+ext)
}
func writeCompressed(src io.Reader, j config.BackupJob, out string) (string, int64, error) {
	if err := os.MkdirAll(filepath.Dir(out), 0750); err != nil {
		return "", 0, err
	}
	ext := ".zst"
	if j.Destination.Compress == "gzip" {
		ext = ".gz"
	}
	tmp, final := out+ext+".tmp", out+ext
	f, err := os.Create(tmp)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	var w io.Writer = f
	var closeFn func() error
	switch j.Destination.Compress {
	case "", "zstd":
		z, e := zstd.NewWriter(f)
		if e != nil {
			return "", 0, e
		}
		w = z
		closeFn = z.Close
	case "gzip":
		z := gzip.NewWriter(f)
		w = z
		closeFn = z.Close
	default:
		return "", 0, fmt.Errorf("unsupported compression %q", j.Destination.Compress)
	}
	if _, err = io.Copy(w, src); err != nil {
		_ = closeFn()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err = closeFn(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	return finishCompressed(f, tmp, final)
}
func finishCompressed(f *os.File, tmp, final string) (string, int64, error) {
	var err error
	if err = f.Sync(); err != nil {
		return "", 0, err
	}
	if err = f.Close(); err != nil {
		return "", 0, err
	}
	if err = os.Rename(tmp, final); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return "", 0, err
	}
	return final, info.Size(), nil
}

package backup

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/client"
	"github.com/robfig/cron/v3"
	"smon/internal/config"
	"smon/internal/dockerutil"
	"smon/internal/notifier"
)

type Scheduler struct {
	cron     *cron.Cron
	cfg      *config.Config
	notifier *notifier.Notifier
	runner   *Runner
}

// NewScheduler 构造调度器，遍历 cfg.BackupJobs 注册 enabled 的 job。
// TODO(codex): 实现。job.Cron 用 cron.ParseStandard 校验（Validate 已做，这里兜底）。
func NewScheduler(cfg *config.Config, n *notifier.Notifier) (*Scheduler, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	c := cron.New()
	r := &Runner{cfg: cfg, notifier: n, lastFail: map[string]bool{}}
	s := &Scheduler{cron: c, cfg: cfg, notifier: n, runner: r}
	for _, job := range cfg.BackupJobs {
		if !job.Enabled {
			continue
		}
		if _, err := cron.ParseStandard(job.Cron); err != nil {
			return nil, fmt.Errorf("job %s: %w", job.Name, err)
		}
		j := job
		if _, err := c.AddFunc(j.Cron, func() {
			timeout := j.TimeoutSec
			if timeout <= 0 {
				timeout = 3600
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
			defer cancel()
			r.Run(ctx, j)
		}); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Start 启动 cron，阻塞直到 ctx 取消。
// TODO(codex): 实现。c.Start() 是异步的，用 ctx.Done() 等待，退出时 c.Stop()。
func (s *Scheduler) Start(ctx context.Context) {
	if s.cron != nil {
		s.cron.Start()
		<-ctx.Done()
		<-s.cron.Stop().Done()
	}
}

// Reload 重新加载配置并重建 cron（SIGHUP 调用）。
// TODO(codex): 实现。c.Stop() → 重新 NewScheduler 的逻辑。
func (s *Scheduler) Reload(ctx context.Context, cfg *config.Config) error {
	if s.cron != nil {
		<-s.cron.Stop().Done()
	}
	next, err := NewScheduler(cfg, s.notifier)
	if err != nil {
		return err
	}
	s.cron = next.cron
	s.cfg = next.cfg
	s.runner = next.runner
	s.cron.Start()
	return nil
}

// RunByName 手动触发指定 job，给 `smon backup run <name>` 用。
// TODO(codex): 实现。找 job → runner.Run。
func (s *Scheduler) RunByName(ctx context.Context, name string) error {
	for _, job := range s.cfg.BackupJobs {
		if job.Name == name {
			if verbose {
				log.Printf("backup job=%s requested manually", job.Name)
			}
			return s.runner.Run(ctx, job)
		}
	}
	return fmt.Errorf("backup job %q not found", name)
}

type Runner struct {
	cfg      *config.Config
	notifier *notifier.Notifier
	mu       sync.Mutex      // 全局串行
	lastFail map[string]bool // job name -> 上次是否失败（用于恢复通知）
	runStamp string
}

var verbose bool

func SetVerbose(enabled bool) { verbose = enabled }

// Run 执行一个 job：停容器 → 备份步骤 → 恢复容器 → 健康等待。
// 全局串行锁，defer 恢复容器是硬要求。
// TODO(codex): 实现。核心状态机，见前面讨论。
func (r *Runner) Run(ctx context.Context, job config.BackupJob) (runErr error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	timeout := job.TimeoutSec
	if timeout <= 0 {
		timeout = 3600
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	r.runStamp = time.Now().Format("20060102-150405")
	logf := func(format string, args ...any) {
		if verbose {
			log.Printf("backup job=%s "+format, append([]any{job.Name}, args...)...)
		}
	}
	logf("started")
	defer func() {
		if runErr != nil {
			logf("failed: %v", runErr)
		} else {
			logf("finished")
		}
	}()
	was, err := r.snapshotRunning(runCtx, job)
	if err != nil {
		r.notifyFailure(runCtx, job, err)
		return err
	}
	defer func() {
		restoreErr := r.restoreContainers(context.Background(), job, was)
		if restoreErr != nil {
			r.notifyFailure(context.Background(), job, restoreErr)
		} else if job.HealthWaitSec > 0 {
			if e := r.waitHealthy(context.Background(), job); e != nil {
				r.notifyFailure(context.Background(), job, e)
			}
		}
	}()
	if err = r.runPreStopSteps(runCtx, job); err == nil {
		logf("stopping containers")
		err = r.stopContainers(runCtx, job)
	}
	if err == nil {
		logf("running backup steps")
		_, _, err = r.runBackupSteps(runCtx, job)
	}
	if err != nil {
		r.notifyFailure(runCtx, job, err)
		return err
	}
	if job.NotifyOnSuccess && r.notifier != nil {
		_ = r.notifier.Send(runCtx, notifier.LevelPassive, "Backup complete", job.Name, "Backup completed")
	}
	r.lastFail[job.Name] = false
	return nil
}

// stopContainers 按 job.Containers.Stop 顺序停。
// TODO(codex): 实现。ContainerStop，超时 job.StopTimeoutSec。IsNotFound 忽略。
func (r *Runner) stopContainers(ctx context.Context, job config.BackupJob) error {
	c, err := dockerutil.New()
	if err != nil {
		return err
	}
	defer c.Close()
	for _, name := range job.Containers.Stop {
		if err := dockerutil.StopContainer(ctx, c, name, job.StopTimeoutSec); err != nil {
			return fmt.Errorf("stop %s: %w", name, err)
		}
	}
	return nil
}

// restoreContainers 只恢复 wasRunning 里标记为 true 的容器，按 Start 顺序。
// TODO(codex): 实现。先 snapshotRunning 记录原本 running 的容器。
func (r *Runner) restoreContainers(ctx context.Context, job config.BackupJob, wasRunning map[string]bool) error {
	if len(job.Containers.Start) == 0 {
		return nil
	}
	c, err := dockerutil.New()
	if err != nil {
		return err
	}
	defer c.Close()
	var errs []string
	for _, name := range job.Containers.Start {
		if !wasRunning[name] {
			continue
		}
		if err := dockerutil.StartContainer(ctx, c, name); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("restore containers: %s", strings.Join(errs, "; "))
	}
	return nil
}

// snapshotRunning 返回容器名 → 是否原本 running。
// TODO(codex): 实现。ContainerInspect → State.Running。
func (r *Runner) snapshotRunning(ctx context.Context, job config.BackupJob) (map[string]bool, error) {
	out := map[string]bool{}
	if len(job.Containers.Stop) == 0 {
		return out, nil
	}
	c, err := dockerutil.New()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	for _, name := range job.Containers.Stop {
		_, running, e := dockerutil.InspectHealth(ctx, c, name)
		if e != nil {
			if strings.Contains(strings.ToLower(e.Error()), "not found") {
				continue
			}
			return nil, e
		}
		out[name] = running
	}
	return out, nil
}

// waitHealthy 轮询直到容器健康或超时。
// TODO(codex): 实现。所有 stop 列表里的容器 Health.Status == healthy，或没定义 HEALTHCHECK 则 Running。
func (r *Runner) waitHealthy(ctx context.Context, job config.BackupJob) error {
	if job.HealthWaitSec <= 0 {
		return nil
	}
	deadline := time.NewTimer(time.Duration(job.HealthWaitSec) * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		c, err := dockerutil.New()
		if err != nil {
			return err
		}
		ready := true
		for _, name := range job.Containers.Stop {
			health, running, e := dockerutil.InspectHealth(ctx, c, name)
			if e != nil || !running || (health != "" && health != "healthy") {
				ready = false
				break
			}
		}
		c.Close()
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("containers did not become healthy")
		case <-ticker.C:
		}
	}
}

// runBackupSteps 依次执行 job.Steps。
// TODO(codex): 实现。每个 step 输出到 job.Destination.Dir/<prefix>-<timestamp>.<ext>.tmp。
func (r *Runner) runBackupSteps(ctx context.Context, job config.BackupJob) (artifact string, size int64, err error) {
	if err := os.MkdirAll(job.Destination.Dir, 0750); err != nil {
		return "", 0, err
	}
	var first string
	var total int64
	for i, spec := range job.Steps {
		if spec.Type == "exec_before_stop" {
			continue
		}
		step, err := NewStep(spec)
		if err != nil {
			return "", total, err
		}
		prefix := spec.Prefix
		if prefix == "" {
			prefix = fmt.Sprintf("step-%d", i+1)
		}
		path := stepOutputBase(job, spec.Directory, prefix, r.runStamp)
		if verbose {
			log.Printf("backup job=%s step=%d type=%s output=%s", job.Name, i+1, spec.Type, path)
		}
		artifact, size, err := step.Run(ctx, job, path)
		if err != nil {
			return first, total, err
		}
		if first == "" {
			first = artifact
		}
		total += size
	}
	r.applyRetention(job)
	return first, total, nil
}

func (r *Runner) runPreStopSteps(ctx context.Context, job config.BackupJob) error {
	var c *client.Client
	for i, spec := range job.Steps {
		if spec.Type != "exec_before_stop" {
			continue
		}
		if c == nil {
			var err error
			c, err = dockerutil.New()
			if err != nil {
				return err
			}
		}
		step, err := NewStep(spec)
		if err != nil {
			c.Close()
			return err
		}
		pre, ok := step.(PreStopStep)
		if !ok {
			c.Close()
			return fmt.Errorf("step %d is not a pre-stop step", i)
		}
		prefix := spec.Prefix
		if prefix == "" {
			prefix = fmt.Sprintf("step-%d", i+1)
		}
		out := stepOutputBase(job, spec.Directory, prefix, r.runStamp)
		if _, _, err = pre.RunBeforeStop(ctx, c, job, out); err != nil {
			c.Close()
			return err
		}
	}
	if c != nil {
		c.Close()
	}
	return nil
}

func stepOutputBase(job config.BackupJob, category, prefix, stamp string) string {
	if stamp == "" {
		stamp = time.Now().Format("20060102-150405")
	}
	if category == "" {
		category = filepath.Base(job.Name)
	}
	return filepath.Join(job.Destination.Dir, category, prefix+"-"+stamp)
}

// applyRetention 删除超过 days 且不是最新 keep_min 个的文件。
// TODO(codex): 实现。按 mtime 排序，保留最新 keep_min 个，其余超 days 的删除。
func (r *Runner) applyRetention(job config.BackupJob) {
	if job.Retention.KeepLast <= 0 && job.Retention.Days <= 0 {
		return
	}
	entries, err := os.ReadDir(job.Destination.Dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		mod  time.Time
	}
	var files []item
	for _, category := range entries {
		if !category.IsDir() {
			continue
		}
		files = files[:0]
		categoryDir := filepath.Join(job.Destination.Dir, category.Name())
		children, readErr := os.ReadDir(categoryDir)
		if readErr != nil {
			continue
		}
		for _, e := range children {
			if e.IsDir() {
				continue
			}
			info, e2 := e.Info()
			if e2 == nil {
				files = append(files, item{filepath.Join(categoryDir, e.Name()), info.ModTime()})
			}
		}
		sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
		cutoff := time.Now().Add(-time.Duration(job.Retention.Days) * 24 * time.Hour)
		for i, f := range files {
			tooMany := job.Retention.KeepLast > 0 && i >= job.Retention.KeepLast
			tooOld := job.Retention.Days > 0 && i >= job.Retention.KeepMin && f.mod.Before(cutoff)
			if tooMany || tooOld {
				_ = os.Remove(f.path)
			}
		}
	}
}

func (r *Runner) notifyFailure(ctx context.Context, job config.BackupJob, err error) {
	r.lastFail[job.Name] = true
	if job.NotifyOnFailure && r.notifier != nil {
		_ = r.notifier.SendDedup(ctx, "backup-failed:"+job.Name, notifier.LevelTimeSensitive, "Backup failed", job.Name, err.Error())
	}
}

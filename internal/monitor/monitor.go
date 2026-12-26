package monitor

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"smon/internal/dockerutil"

	"smon/internal/config"
	"smon/internal/notifier"
)

type Monitor struct {
	cfg      config.MonitorConfig
	notifier *notifier.Notifier
	hostname string

	// 去抖状态
	cpuConsec int
	memConsec int
	ioConsec  int
	alerted   map[string]bool // 避免重复告警，值回落才复位
	mu        sync.Mutex
}

// New 构造 Monitor，获取 hostname。
// TODO(codex): 实现。
func New(cfg config.MonitorConfig, n *notifier.Notifier) *Monitor {
	host, _ := os.Hostname()
	return &Monitor{cfg: cfg, notifier: n, hostname: host, alerted: make(map[string]bool)}
}

// Run 主循环，time.Ticker 按 interval 采样，ctx.Done() 退出。
// TODO(codex): 实现。
func (m *Monitor) Run(ctx context.Context) {
	interval := time.Duration(m.cfg.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	m.sampleCPU()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.checkThreshold("cpu", m.sampleCPU(), m.cfg.CPU, &m.cpuConsec)
			m.checkThreshold("memory", m.sampleMemory(), m.cfg.Memory, &m.memConsec)
			m.checkIO(m.sampleIO())
			if m.cfg.Containers.HealthCheck {
				m.checkContainers(ctx)
			}
		}
	}
}

// sampleCPU 返回当前 CPU 使用率。注意 gopsutil 第一次调用返回 0，要预采样一次丢弃。
// TODO(codex): 实现。cpu.Percent(0, false) 取总使用率。
func (m *Monitor) sampleCPU() float64 {
	values, err := cpu.Percent(0, false)
	if err != nil || len(values) == 0 {
		return 0
	}
	return values[0]
}

// sampleMemory 返回内存使用率。
// TODO(codex): 实现。mem.VirtualMemory() → UsedPercent。
func (m *Monitor) sampleMemory() float64 {
	v, err := mem.VirtualMemory()
	if err != nil {
		return 0
	}
	return v.UsedPercent
}

// sampleIO 返回最大磁盘 await(ms)。多盘取最大值。
// TODO(codex): 实现。disk.IOCounters() → 每个盘算 await = (ReadTime+WriteTime)/ops，取 max。
func (m *Monitor) sampleIO() float64 {
	counters, err := disk.IOCounters()
	if err != nil {
		return 0
	}
	var max float64
	for _, d := range counters {
		ops := d.ReadCount + d.WriteCount
		if ops == 0 {
			continue
		}
		await := float64(d.ReadTime+d.WriteTime) / float64(ops)
		if await > max {
			max = await
		}
	}
	return max
}

// checkThreshold 去抖逻辑：超阈值 consecutive++，达阈值且未告警过则触发；
// 低于阈值则复位 consecutive 和 alerted。
// TODO(codex): 实现。参数：当前值、规则、consec 计数指针、alerted key。
func (m *Monitor) checkThreshold(key string, value float64, rule config.ThresholdRule, consec *int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	threshold := rule.WarnPercent
	level := notifier.LevelActive
	if value >= rule.CriticalPercent && rule.CriticalPercent > 0 {
		level = notifier.LevelTimeSensitive
	}
	if threshold <= 0 || value < threshold {
		*consec = 0
		m.alerted[key] = false
		return
	}
	*consec++
	required := rule.Consecutive
	if required < 1 {
		required = 1
	}
	if *consec >= required && !m.alerted[key] {
		m.alerted[key] = true
		if m.notifier != nil {
			go m.notifier.Send(context.Background(), level, "smon alert", m.hostname, fmt.Sprintf("%s %.1f%%", key, value))
		}
	}
}

func (m *Monitor) checkIO(value float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.IO.AwaitWarnMS <= 0 || value < m.cfg.IO.AwaitWarnMS {
		m.ioConsec = 0
		m.alerted["io"] = false
		return
	}
	m.ioConsec++
	if m.ioConsec >= 3 && !m.alerted["io"] {
		m.alerted["io"] = true
		go m.alert("io", fmt.Sprintf("Disk await %.1fms", value))
	}
}

// checkContainers 检查容器健康状态和重启次数。
// TODO(codex): 实现。docker client ContainerList → Inspect → State.Health.Status != healthy
// 或 RestartCount > threshold 则告警。需要传入 docker client（下一节补）。
func (m *Monitor) checkContainers(ctx context.Context) {
	c, err := dockerutil.New()
	if err != nil {
		return
	}
	defer c.Close()
	items, err := c.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		return
	}
	for _, item := range items {
		info, err := c.ContainerInspect(ctx, item.ID)
		if err != nil || info.State == nil {
			continue
		}
		name := strings.TrimPrefix(info.Name, "/")
		unhealthy := info.State.Health != nil && info.State.Health.Status != "healthy"
		restarted := m.cfg.Containers.RestartWarnThreshold >= 0 && info.RestartCount > m.cfg.Containers.RestartWarnThreshold
		if unhealthy || restarted {
			m.alert("container:"+name, "Container unhealthy or restarting: "+name)
		} else {
			m.mu.Lock()
			m.alerted["container:"+name] = false
			m.mu.Unlock()
		}
	}
}

func (m *Monitor) alert(key, body string) {
	m.mu.Lock()
	if m.alerted[key] {
		m.mu.Unlock()
		return
	}
	m.alerted[key] = true
	m.mu.Unlock()
	if m.notifier != nil {
		_ = m.notifier.Send(context.Background(), notifier.LevelCritical, "smon alert", m.hostname, body)
	}
}

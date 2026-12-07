package server

import (
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

type systemInfo struct {
	TotalMemory   uint64  `json:"total_memory"`
	UsedMemory    uint64  `json:"used_memory"`
	ProcessMemory uint64  `json:"process_memory"`
	UsedCPU       float64 `json:"used_cpu"`
	ProcessCPU    float64 `json:"process_cpu"`
	TotalDisk     uint64  `json:"total_disk"`
	AvailableDisk uint64  `json:"available_disk"`
}

type systemInfoSampler struct {
	mu      sync.Mutex
	sampled time.Time
	info    systemInfo
	process *process.Process
}

func (s *systemInfoSampler) snapshot(ctx context.Context, mediaDir, dataDir string) systemInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.sampled) < 2*time.Second {
		return s.info
	}
	s.sampled = time.Now()
	info := s.info
	if usage, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		info.TotalMemory, info.UsedMemory = usage.Total, usage.Used
	}
	if usage, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(usage) > 0 {
		info.UsedCPU = usage[0]
	}
	if s.process == nil {
		s.process, _ = process.NewProcessWithContext(ctx, int32(os.Getpid()))
	}
	if s.process != nil {
		if usage, err := s.process.MemoryInfoWithContext(ctx); err == nil && usage != nil {
			info.ProcessMemory = usage.RSS
		}
		if usage, err := s.process.PercentWithContext(ctx, 0); err == nil {
			info.ProcessCPU = min(100, usage/float64(runtime.NumCPU()))
		}
	}
	usage, err := disk.UsageWithContext(ctx, mediaDir)
	if err != nil {
		usage, err = disk.UsageWithContext(ctx, dataDir)
	}
	if err == nil {
		info.TotalDisk, info.AvailableDisk = usage.Total, usage.Free
	}
	s.info = info
	return info
}

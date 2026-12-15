package overview

import (
	"runtime"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/disk"
	"github.com/shirou/gopsutil/host"
	"github.com/shirou/gopsutil/load"
	"github.com/shirou/gopsutil/mem"
)

// CollectHost reads the usage of this machine. Every value comes from /proc or a statfs call, nothing samples
// or sleeps: CPU is the average since the previous call (or since the process started). diskPath is the folder
// whose filesystem is reported, normally the servers folder. Values that cannot be read stay zero.
func CollectHost(diskPath string) *HostStats {
	h := &HostStats{CPUCores: runtime.NumCPU()}
	if p, err := cpu.Percent(0, false); err == nil && len(p) > 0 {
		h.CPUPercent = p[0]
	}
	if l, err := load.Avg(); err == nil && l != nil {
		h.Load1 = l.Load1
	}
	if m, err := mem.VirtualMemory(); err == nil && m != nil {
		h.MemoryTotal = m.Total
		h.MemoryUsed = m.Total - m.Available
	}
	if diskPath != "" {
		if d, err := disk.Usage(diskPath); err == nil && d != nil {
			h.DiskTotal = d.Total
			h.DiskUsed = d.Used
		}
	}
	if u, err := host.Uptime(); err == nil {
		h.UptimeSeconds = u
	}
	return h
}

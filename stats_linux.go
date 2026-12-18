package main

import (
	"context"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type machineStats struct {
	MemUsed  uint64  `json:"memUsed"`
	MemTotal uint64  `json:"memTotal"`
	CPU      float64 `json:"cpu"`
	DiskFree uint64  `json:"diskFree"`
	GPUUsed  uint64  `json:"gpuUsed"`
	GPUTotal uint64  `json:"gpuTotal"`
	Uptime   int64   `json:"uptime"`
}

var gpu struct {
	sync.Mutex
	used, total uint64
	at          time.Time
	missing     bool
}

func (a *agent) stats() machineStats {
	var s machineStats
	mem := meminfo()
	s.MemTotal = mem["MemTotal"]
	s.MemUsed = mem["MemTotal"] - mem["MemAvailable"]
	s.CPU = a.cpuPercent()
	// No WSL, o disco do Ubuntu cresce dentro do C:, então o espaço real é o do C:.
	disk := "/mnt/c"
	if !isMount(disk) {
		disk = "/"
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(disk, &fs) == nil {
		s.DiskFree = fs.Bavail * uint64(fs.Bsize)
	}
	s.GPUUsed, s.GPUTotal = gpuMemory()
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f, _ := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
		s.Uptime = int64(f)
	}
	return s
}

func isMount(p string) bool {
	b, _ := os.ReadFile("/proc/mounts")
	return strings.Contains(string(b), " "+p+" ")
}

func meminfo() map[string]uint64 {
	out := map[string]uint64{}
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		if f := strings.Fields(v); len(f) > 0 {
			n, _ := strconv.ParseUint(f[0], 10, 64)
			out[k] = n * 1024
		}
	}
	return out
}

func (a *agent) cpuPercent() float64 {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 9 {
		return 0
	}
	var total, idle uint64
	for i, v := range f[1:9] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(a.cpuAt) < 500*time.Millisecond {
		return a.cpu
	}
	if a.prevCPU[0] > 0 && total > a.prevCPU[0] {
		a.cpu = 100 * (1 - float64(idle-a.prevCPU[1])/float64(total-a.prevCPU[0]))
	}
	a.prevCPU = [2]uint64{total, idle}
	a.cpuAt = time.Now()
	return a.cpu
}

// Consultar a placa custa caro, então só a cada 10 segundos.
func gpuMemory() (uint64, uint64) {
	gpu.Lock()
	defer gpu.Unlock()
	if gpu.missing || time.Since(gpu.at) < 10*time.Second {
		return gpu.used, gpu.total
	}
	gpu.at = time.Now()
	bin := "/usr/lib/wsl/lib/nvidia-smi"
	if _, err := os.Stat(bin); err != nil {
		if bin, err = exec.LookPath("nvidia-smi"); err != nil {
			gpu.missing = true
			return 0, 0
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--query-gpu=memory.used,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return gpu.used, gpu.total
	}
	line, _, _ := strings.Cut(string(out), "\n")
	if p := strings.Split(line, ","); len(p) == 2 {
		u, _ := strconv.ParseUint(strings.TrimSpace(p[0]), 10, 64)
		t, _ := strconv.ParseUint(strings.TrimSpace(p[1]), 10, 64)
		gpu.used, gpu.total = u<<20, t<<20
	}
	return gpu.used, gpu.total
}

type process struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	Cmd  string  `json:"cmd"`
	Mem  uint64  `json:"mem"`
	CPU  float64 `json:"cpu"`
	Mine bool    `json:"mine"`
}

func listProcesses() []process {
	ticks := func() map[int]uint64 {
		m := map[int]uint64{}
		for _, pid := range pids() {
			if f := statFields(pid); len(f) > 13 {
				u, _ := strconv.ParseUint(f[11], 10, 64)
				k, _ := strconv.ParseUint(f[12], 10, 64)
				m[pid] = u + k
			}
		}
		return m
	}
	before := ticks()
	start := time.Now()
	time.Sleep(350 * time.Millisecond)
	after := ticks()
	elapsed := time.Since(start).Seconds()
	me := os.Getuid()
	out := []process{}
	for pid, t := range after {
		base := "/proc/" + strconv.Itoa(pid)
		f := statFields(pid)
		if len(f) < 22 {
			continue
		}
		rss, _ := strconv.ParseUint(f[21], 10, 64)
		if rss == 0 {
			continue // processos internos do kernel
		}
		name, _ := os.ReadFile(base + "/comm")
		cmd, _ := os.ReadFile(base + "/cmdline")
		p := process{PID: pid, Name: strings.TrimSpace(string(name)), Cmd: strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " ")), Mem: rss * uint64(os.Getpagesize())}
		if len(p.Cmd) > 300 {
			p.Cmd = strings.ToValidUTF8(p.Cmd[:300], "")
		}
		if b, ok := before[pid]; ok && t >= b {
			p.CPU = float64(t-b) / 100 / elapsed * 100
		}
		if st, err := os.Stat(base); err == nil {
			p.Mine = int(st.Sys().(*syscall.Stat_t).Uid) == me
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mem > out[j].Mem })
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

func pids() []int {
	d, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range d {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// Campos de /proc/PID/stat depois do nome, que pode conter espaços.
func statFields(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	i := strings.LastIndexByte(string(b), ')')
	if i < 0 {
		return nil
	}
	return strings.Fields(string(b)[i+1:])
}

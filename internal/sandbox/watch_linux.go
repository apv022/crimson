package sandbox

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A limit on address space breaks solvers that reserve more than they use,
// and the kernel's limit on processes counts all of a user's. So Crimson
// watches what the processes of a job really hold.

const watchEvery = 200 * time.Millisecond

// watch returns when stop is closed, with the largest memory it saw in KB, or
// when a limit is passed, with the reason.
func watch(root int, lim Limits, stop <-chan struct{}) (peakKB int64, why string) {
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	page := int64(os.Getpagesize() / 1024)
	limitKB := int64(lim.MaxMemoryMB) * 1024
	var next time.Time
	for {
		var procs, tasks int
		var rss int64
		pids := descendants(root)
		for _, pid := range pids {
			if pid == root {
				continue
			}
			f := statFields(pid)
			if len(f) < 22 || f[0] == "Z" {
				continue
			}
			procs++
			n, _ := strconv.Atoi(f[17])
			tasks += n
			r, _ := strconv.ParseInt(f[21], 10, 64)
			rss += r * page
		}
		switch {
		case procs > lim.Processes:
			return peakKB, fmt.Sprintf("it ran more than %d processes at once", lim.Processes)
		case tasks > lim.Processes*threadsPerProcess:
			return peakKB, fmt.Sprintf("it ran more than %d threads at once", lim.Processes*threadsPerProcess)
		}
		// Memory shared by several processes counts once per process here, so
		// look closer before acting on it.
		if rss > limitKB && time.Now().After(next) {
			start := time.Now()
			if shared := proportional(pids, root); shared > 0 {
				rss = shared
				next = time.Now().Add(10 * time.Since(start))
			}
			if rss > limitKB {
				return max(peakKB, rss), fmt.Sprintf("it used %s of memory in %s, over the limit of %s", size(rss), count(procs, "process", "processes"), size(limitKB))
			}
		}
		if rss <= limitKB {
			peakKB = max(peakKB, rss)
		}
		select {
		case <-stop:
			return peakKB, ""
		case <-tick.C:
		}
	}
}

// proportional sums memory with shared pages divided among their users.
func proportional(pids []int, root int) int64 {
	var sum int64
	for _, pid := range pids {
		if pid == root {
			continue
		}
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
		if err != nil {
			if os.IsNotExist(err) || strings.Contains(err.Error(), syscall.ESRCH.Error()) {
				continue
			}
			return 0
		}
		if _, rest, ok := bytes.Cut(b, []byte("\nPss:")); ok {
			if f := bytes.Fields(rest); len(f) > 0 {
				n, _ := strconv.ParseInt(string(f[0]), 10, 64)
				sum += n
			}
		}
	}
	return sum
}

func size(kb int64) string { return strconv.FormatFloat(float64(kb)/(1<<20), 'f', 1, 64) + " GB" }

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// memoryMB is the memory of this computer, or of the container around Crimson.
var memoryMB = sync.OnceValue(func() int {
	kb := int64(math.MaxInt64)
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		if _, rest, ok := strings.Cut(string(b), "MemTotal:"); ok {
			if f := strings.Fields(rest); len(f) > 0 {
				if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					kb = n
				}
			}
		}
	}
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		if _, dir, ok := strings.Cut(strings.TrimSpace(string(b)), "0::/"); ok {
			for dir = "/" + dir; ; dir = dir[:strings.LastIndexByte(dir, '/')] {
				if b, err := os.ReadFile("/sys/fs/cgroup" + dir + "/memory.max"); err == nil {
					if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
						kb = min(kb, n/1024)
					}
				}
				if !strings.Contains(dir, "/") {
					break
				}
			}
		}
	}
	if kb == math.MaxInt64 {
		return 8192
	}
	return int(kb / 1024)
})

// userTasks counts the threads of this user, which is what the kernel's own
// limit counts.
func userTasks() int {
	entries, _ := os.ReadDir("/proc")
	uid, n := uint32(os.Getuid()), 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		var st syscall.Stat_t
		if syscall.Stat("/proc/"+e.Name(), &st) != nil || st.Uid != uid {
			continue
		}
		if f := statFields(pid); len(f) > 17 {
			t, _ := strconv.Atoi(f[17])
			n += t
		}
	}
	return n
}

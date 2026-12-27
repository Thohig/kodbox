// Package sysinfo läser några uppgifter om servern Kodbox kör på:
// operativsystem, processor, minne och ledigt diskutrymme.
//
// Det som inte går att ta reda på lämnas tomt, så att samma kod
// fungerar på Linux (servern) och macOS (utveckling).
package sysinfo

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Info struct {
	OS        string // till exempel "Debian GNU/Linux 13 (trixie)"
	CPUs      int
	Load      float64 // belastning senaste minuten, -1 om okänd
	MemTotal  uint64  // byte, 0 om okänt
	MemFree   uint64  // byte som går att använda
	DiskTotal uint64  // byte på disken där data ligger
	DiskFree  uint64
	Started   time.Time // när Kodbox startade
}

var started = time.Now()

// Reader läser uppgifterna högst var tionde sekund, hur många som än
// tittar på dem.
type Reader struct {
	dir string

	mu   sync.Mutex
	info Info
	at   time.Time
}

// NewReader ger en läsare som mäter disken där dir ligger.
func NewReader(dir string) *Reader { return &Reader{dir: dir} }

func (r *Reader) Get() Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.at) > 10*time.Second {
		r.info, r.at = read(r.dir), time.Now()
	}
	return r.info
}

func read(dir string) Info {
	info := Info{OS: osName(), CPUs: runtime.NumCPU(), Load: -1, Started: started}
	if fields := strings.Fields(readFile("/proc/loadavg")); len(fields) > 0 {
		if load, err := strconv.ParseFloat(fields[0], 64); err == nil {
			info.Load = load
		}
	}
	mem := parseMeminfo(readFile("/proc/meminfo"))
	info.MemTotal, info.MemFree = mem["MemTotal"], mem["MemAvailable"]

	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) == nil {
		info.DiskTotal = uint64(fs.Blocks) * uint64(fs.Bsize)
		info.DiskFree = uint64(fs.Bavail) * uint64(fs.Bsize)
	}
	return info
}

func readFile(name string) string {
	data, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	return string(data)
}

// osName är systemets namn så som det självt anger det.
func osName() string {
	if name := parseOSRelease(readFile("/etc/os-release")); name != "" {
		return name
	}
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}

func parseOSRelease(content string) string {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		if value, ok := strings.CutPrefix(scanner.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(value, `"'`)
		}
	}
	return ""
}

// parseMeminfo läser /proc/meminfo, där värdena står i kB, till byte.
func parseMeminfo(content string) map[string]uint64 {
	values := map[string]uint64{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		key, rest, ok := strings.Cut(scanner.Text(), ":")
		fields := strings.Fields(rest)
		if !ok || len(fields) == 0 {
			continue
		}
		if kb, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
			values[key] = kb * 1024
		}
	}
	return values
}

// Size skriver ett antal byte med lämplig enhet, till exempel "3,7 GB".
func Size(bytes uint64) string {
	units := []string{"B", "kB", "MB", "GB", "TB"}
	value, unit := float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 || value >= 100 {
		return strconv.FormatFloat(value, 'f', 0, 64) + " " + units[unit]
	}
	return strings.Replace(strconv.FormatFloat(value, 'f', 1, 64), ".", ",", 1) + " " + units[unit]
}

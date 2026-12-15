// Package monitor builds the Monitor.Get / Sample dictionary from /proc,
// /sys and the hardware backends (docs/api-dbus.md §6).
package monitor

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"acerctl/daemon/internal/hw"
)

// maxGPUPowerW is the sanity bound for GPU power readings.
const maxGPUPowerW = 400.0

// Sampler keeps the deltas needed for CPU usage, power and network rates.
type Sampler struct {
	hw *hw.Hardware

	mu                    sync.Mutex
	lastIdle              uint64
	lastTotal             uint64
	lastEnergyMicroJoules uint64
	lastRx                uint64
	lastTx                uint64
	lastTime              time.Time
}

// New returns a sampler over the given hardware.
func New(hardware *hw.Hardware) *Sampler { return &Sampler{hw: hardware} }

// Sample returns one reading. Keys are absent when their source is.
func (s *Sampler) Sample() map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	elapsedSeconds := now.Sub(s.lastTime).Seconds()
	isFirst := s.lastTime.IsZero()
	out := map[string]interface{}{"ts": uint64(now.UnixMilli())}

	cpu := map[string]interface{}{}
	if idle, total, ok := cpuTimes(); ok {
		if !isFirst && total > s.lastTotal {
			busy := float64((total-s.lastTotal)-(idle-s.lastIdle)) / float64(total-s.lastTotal)
			cpu["usage"] = uint32(math.Round(busy * 100))
		}
		s.lastIdle, s.lastTotal = idle, total
	}
	if freqMHz, ok := cpuFreqMHz(); ok {
		cpu["freq"] = freqMHz
	}
	if energyMicroJoules, ok := readU64("/sys/class/powercap/intel-rapl:0/energy_uj"); ok {
		if !isFirst && elapsedSeconds > 0 && energyMicroJoules >= s.lastEnergyMicroJoules {
			cpu["power"] = float64(energyMicroJoules-s.lastEnergyMicroJoules) / 1e6 / elapsedSeconds
		}
		s.lastEnergyMicroJoules = energyMicroJoules
	}
	if s.hw.Thermal != nil {
		if temps, err := s.hw.Thermal.Temps(); err == nil {
			if temp, ok := temps["cpu"]; ok {
				cpu["temp"] = temp
			}
		}
	}
	if len(cpu) > 0 {
		out["cpu"] = cpu
	}

	if s.hw.GPU != nil {
		if reading, err := s.hw.GPU.Sample(); err == nil && reading.Off {
			out["gpu"] = map[string]interface{}{"active": false}
		} else if err == nil {
			gpu := map[string]interface{}{"active": true, "temp": reading.Temp, "usage": reading.Usage, "clock": reading.Clock, "mem_clock": reading.MemClock}
			// The first reading after the dGPU wakes from D3cold reports a
			// bogus power draw (590 W seen on the RTX 4060); drop it.
			if reading.Power > 0 && reading.Power < maxGPUPowerW {
				gpu["power"] = reading.Power
			}
			out["gpu"] = gpu
		}
	}

	if s.hw.Fans != nil {
		if rpm, err := s.hw.Fans.RPM(); err == nil { // not State(): mode/speed cost WMI calls
			fans := map[string]interface{}{}
			for id, speed := range rpm {
				fans[id] = speed
			}
			out["fans"] = fans
		}
	}

	if used, total, ok := memInfo(); ok {
		out["ram"] = map[string]interface{}{"used": used, "total": total}
	}

	if rx, tx, ok := netTotals(); ok {
		if !isFirst && elapsedSeconds > 0 && rx >= s.lastRx && tx >= s.lastTx {
			out["net"] = map[string]interface{}{
				"rx": uint64(float64(rx-s.lastRx) / elapsedSeconds),
				"tx": uint64(float64(tx-s.lastTx) / elapsedSeconds),
			}
		}
		s.lastRx, s.lastTx = rx, tx
	}

	if s.hw.Battery != nil {
		power, powerErr := s.hw.Battery.Power()
		health, healthErr := s.hw.Battery.Health()
		if powerErr == nil && healthErr == nil {
			battery := map[string]interface{}{"percent": power.Percent, "status": health.Status,
				"voltage": health.Voltage, "current": health.Current}
			if !math.IsNaN(health.Temp) {
				battery["temp"] = health.Temp
			}
			out["battery"] = battery
		}
	}

	s.lastTime = now
	return out
}

func cpuTimes() (idle, total uint64, ok bool) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return 0, 0, false
	}
	fields := strings.Fields(scanner.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i, field := range fields[1:] {
		value, _ := strconv.ParseUint(field, 10, 64)
		total += value
		if i == 3 || i == 4 { // idle, iowait
			idle += value
		}
	}
	return idle, total, true
}

func cpuFreqMHz() (uint32, bool) {
	paths, _ := filepath.Glob("/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq")
	if len(paths) == 0 {
		return 0, false
	}
	var sum, count uint64
	for _, path := range paths {
		if value, ok := readU64(path); ok {
			sum += value
			count++
		}
	}
	if count == 0 {
		return 0, false
	}
	return uint32(sum / count / 1000), true
}

func memInfo() (used, total uint64, ok bool) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()
	var available uint64
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = value * 1024
		case "MemAvailable:":
			available = value * 1024
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	return total - available, total, true
}

func netTotals() (rx, tx uint64, ok bool) {
	file, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(line[:i])
		if name == "lo" || strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") {
			continue
		}
		fields := strings.Fields(line[i+1:])
		if len(fields) < 9 {
			continue
		}
		received, _ := strconv.ParseUint(fields[0], 10, 64)
		transmitted, _ := strconv.ParseUint(fields[8], 10, 64)
		rx += received
		tx += transmitted
		ok = true
	}
	return rx, tx, ok
}

func readU64(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return value, err == nil
}

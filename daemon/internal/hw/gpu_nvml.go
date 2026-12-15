package hw

import (
	"fmt"
	"log/slog"

	"github.com/NVIDIA/go-nvml/pkg/nvml"
)

// nvmlGPU reads the discrete GPU through libnvidia-ml.so (loaded at run
// time by go-nvml); without the library or the driver it is simply absent.
type nvmlGPU struct{ device nvml.Device }

func probeNVML() *nvmlGPU {
	if ret := nvml.Init(); ret != nvml.SUCCESS {
		slog.Info("NVML unavailable", "ret", nvml.ErrorString(ret))
		return nil
	}
	count, ret := nvml.DeviceGetCount()
	if ret != nvml.SUCCESS || count == 0 {
		nvml.Shutdown()
		return nil
	}
	device, ret := nvml.DeviceGetHandleByIndex(0)
	if ret != nvml.SUCCESS {
		nvml.Shutdown()
		return nil
	}
	name, _ := device.GetName()
	slog.Info("NVML ready", "gpu", name)
	return &nvmlGPU{device: device}
}

func (ng *nvmlGPU) Sample() (GPUSample, error) {
	var sample GPUSample
	temp, ret := ng.device.GetTemperature(nvml.TEMPERATURE_GPU)
	if ret != nvml.SUCCESS {
		return sample, fmt.Errorf("nvml temperature: %s", nvml.ErrorString(ret))
	}
	sample.Temp = float64(temp)
	if rates, ret := ng.device.GetUtilizationRates(); ret == nvml.SUCCESS {
		sample.Usage = rates.Gpu
	}
	if clock, ret := ng.device.GetClockInfo(nvml.CLOCK_GRAPHICS); ret == nvml.SUCCESS {
		sample.Clock = clock
	}
	if clock, ret := ng.device.GetClockInfo(nvml.CLOCK_MEM); ret == nvml.SUCCESS {
		sample.MemClock = clock
	}
	if milliwatts, ret := ng.device.GetPowerUsage(); ret == nvml.SUCCESS {
		sample.Power = float64(milliwatts) / 1000
	}
	return sample, nil
}

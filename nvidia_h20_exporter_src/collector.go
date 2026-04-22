package main

import (
	"log"
	"strconv"
	"sync"

	"github.com/NVIDIA/go-nvml/pkg/nvml"
	"github.com/prometheus/client_golang/prometheus"
)

const namespace = "nvidia_h20"

// nvlinkMaxLinks is the maximum number of NVLink connections per GPU.
// H20 (Hopper GH100) supports up to 18 NVLink 4.0 links.
const nvlinkMaxLinks = 18

var gpuLabels = []string{"index", "uuid", "name"}
var nvlinkLabels = []string{"index", "uuid", "name", "link"}
var throttleLabels = []string{"index", "uuid", "name", "reason"}

// GPUCollector implements prometheus.Collector for NVIDIA H20 GPUs.
type GPUCollector struct {
	mu sync.Mutex

	// Availability
	gpuUp *prometheus.Desc

	// Utilization
	gpuUtil     *prometheus.Desc
	memUtil     *prometheus.Desc
	encoderUtil *prometheus.Desc
	decoderUtil *prometheus.Desc

	// Memory (HBM3)
	memTotal     *prometheus.Desc
	memUsed      *prometheus.Desc
	memFree      *prometheus.Desc
	bar1MemTotal *prometheus.Desc
	bar1MemUsed  *prometheus.Desc

	// Temperature
	gpuTemp *prometheus.Desc

	// Power
	powerUsage *prometheus.Desc
	powerLimit *prometheus.Desc

	// Clocks
	clockSM       *prometheus.Desc
	clockMem      *prometheus.Desc
	clockGraphics *prometheus.Desc

	// PCIe throughput (KB/s, sampled over ~20ms window)
	pcieTxThroughput *prometheus.Desc
	pcieRxThroughput *prometheus.Desc

	// NVLink 4.0
	nvlinkState   *prometheus.Desc
	nvlinkRxBytes *prometheus.Desc
	nvlinkTxBytes *prometheus.Desc

	// ECC errors (HBM3 supports hardware ECC)
	eccVolCorr  *prometheus.Desc
	eccVolUncorr  *prometheus.Desc
	eccAggCorr  *prometheus.Desc
	eccAggUncorr  *prometheus.Desc

	// Clock throttle reasons
	throttleReason *prometheus.Desc

	// Running processes
	computeProcs  *prometheus.Desc
	graphicsProcs *prometheus.Desc
}

func newDesc(name, help string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "", name),
		help, labels, nil,
	)
}

// NewGPUCollector creates a new collector with all metric descriptors.
func NewGPUCollector() *GPUCollector {
	return &GPUCollector{
		gpuUp: newDesc("up",
			"GPU accessibility (1=reachable via NVML, 0=error)", gpuLabels),

		gpuUtil: newDesc("utilization_gpu_percent",
			"GPU SM (compute) utilization, percent", gpuLabels),
		memUtil: newDesc("utilization_memory_percent",
			"GPU memory interface utilization, percent", gpuLabels),
		encoderUtil: newDesc("utilization_encoder_percent",
			"Video encoder utilization, percent", gpuLabels),
		decoderUtil: newDesc("utilization_decoder_percent",
			"Video decoder utilization, percent", gpuLabels),

		memTotal: newDesc("memory_total_bytes",
			"Total HBM3 framebuffer memory, bytes", gpuLabels),
		memUsed: newDesc("memory_used_bytes",
			"Used HBM3 framebuffer memory, bytes", gpuLabels),
		memFree: newDesc("memory_free_bytes",
			"Free HBM3 framebuffer memory, bytes", gpuLabels),
		bar1MemTotal: newDesc("bar1_memory_total_bytes",
			"Total BAR1 (CPU-visible) memory, bytes", gpuLabels),
		bar1MemUsed: newDesc("bar1_memory_used_bytes",
			"Used BAR1 memory, bytes", gpuLabels),

		gpuTemp: newDesc("temperature_gpu_celsius",
			"GPU die temperature, degrees Celsius", gpuLabels),

		powerUsage: newDesc("power_usage_watts",
			"Current board power consumption, watts", gpuLabels),
		powerLimit: newDesc("power_limit_watts",
			"Active power management limit, watts", gpuLabels),

		clockSM: newDesc("clock_sm_mhz",
			"Current SM clock frequency, MHz", gpuLabels),
		clockMem: newDesc("clock_memory_mhz",
			"Current HBM3 memory clock frequency, MHz", gpuLabels),
		clockGraphics: newDesc("clock_graphics_mhz",
			"Current graphics clock frequency, MHz", gpuLabels),

		// PCIe throughput is a sampled rate (NVML ~20ms window), not cumulative.
		pcieTxThroughput: newDesc("pcie_tx_kilobytes_per_second",
			"PCIe TX throughput, KB/s (20ms sample)", gpuLabels),
		pcieRxThroughput: newDesc("pcie_rx_kilobytes_per_second",
			"PCIe RX throughput, KB/s (20ms sample)", gpuLabels),

		nvlinkState: newDesc("nvlink_state",
			"NVLink 4.0 per-link state (1=active, 0=inactive)", nvlinkLabels),
		nvlinkRxBytes: newDesc("nvlink_rx_bytes_total",
			"NVLink RX cumulative bytes per link", nvlinkLabels),
		nvlinkTxBytes: newDesc("nvlink_tx_bytes_total",
			"NVLink TX cumulative bytes per link", nvlinkLabels),

		eccVolCorr: newDesc("ecc_volatile_corrected_total",
			"Volatile corrected (single-bit) ECC errors since last driver load", gpuLabels),
		eccVolUncorr: newDesc("ecc_volatile_uncorrected_total",
			"Volatile uncorrected (double-bit) ECC errors since last driver load", gpuLabels),
		eccAggCorr: newDesc("ecc_aggregate_corrected_total",
			"Aggregate corrected ECC errors since last driver or board reset", gpuLabels),
		eccAggUncorr: newDesc("ecc_aggregate_uncorrected_total",
			"Aggregate uncorrected ECC errors since last driver or board reset", gpuLabels),

		throttleReason: newDesc("throttle_reason_active",
			"Clock throttle reason currently active (1=yes, 0=no)", throttleLabels),

		computeProcs: newDesc("compute_processes_total",
			"Number of active compute processes on the GPU", gpuLabels),
		graphicsProcs: newDesc("graphics_processes_total",
			"Number of active graphics processes on the GPU", gpuLabels),
	}
}

// Describe sends all metric descriptors to the channel.
func (c *GPUCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range c.allDescs() {
		ch <- d
	}
}

func (c *GPUCollector) allDescs() []*prometheus.Desc {
	return []*prometheus.Desc{
		c.gpuUp,
		c.gpuUtil, c.memUtil, c.encoderUtil, c.decoderUtil,
		c.memTotal, c.memUsed, c.memFree, c.bar1MemTotal, c.bar1MemUsed,
		c.gpuTemp,
		c.powerUsage, c.powerLimit,
		c.clockSM, c.clockMem, c.clockGraphics,
		c.pcieTxThroughput, c.pcieRxThroughput,
		c.nvlinkState, c.nvlinkRxBytes, c.nvlinkTxBytes,
		c.eccVolCorr, c.eccVolUncorr, c.eccAggCorr, c.eccAggUncorr,
		c.throttleReason,
		c.computeProcs, c.graphicsProcs,
	}
}

// Collect gathers metrics from all GPUs and sends them to the channel.
func (c *GPUCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()

	count, ret := nvml.DeviceGetCount()
	if ret != nvml.SUCCESS {
		log.Printf("DeviceGetCount failed: %v", nvml.ErrorString(ret))
		return
	}
	for i := 0; i < count; i++ {
		c.collectDevice(ch, i)
	}
}

func (c *GPUCollector) collectDevice(ch chan<- prometheus.Metric, idx int) {
	device, ret := nvml.DeviceGetHandleByIndex(idx)
	if ret != nvml.SUCCESS {
		log.Printf("DeviceGetHandleByIndex(%d) failed: %v", idx, nvml.ErrorString(ret))
		return
	}

	index := strconv.Itoa(idx)

	uuid, ret := device.GetUUID()
	if ret != nvml.SUCCESS {
		uuid = "unknown"
	}
	name, ret := device.GetName()
	if ret != nvml.SUCCESS {
		name = "unknown"
	}

	labels := []string{index, uuid, name}

	g := func(desc *prometheus.Desc, val float64, extra ...string) {
		lv := labels
		if len(extra) > 0 {
			lv = append(append(make([]string, 0, len(labels)+len(extra)), labels...), extra...)
		}
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, val, lv...)
	}
	ctr := func(desc *prometheus.Desc, val float64) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, val, labels...)
	}

	g(c.gpuUp, 1)

	// --- Utilization ---
	if util, ret := device.GetUtilizationRates(); ret == nvml.SUCCESS {
		g(c.gpuUtil, float64(util.Gpu))
		g(c.memUtil, float64(util.Memory))
	}
	if eu, _, ret := device.GetEncoderUtilization(); ret == nvml.SUCCESS {
		g(c.encoderUtil, float64(eu))
	}
	if du, _, ret := device.GetDecoderUtilization(); ret == nvml.SUCCESS {
		g(c.decoderUtil, float64(du))
	}

	// --- Memory ---
	if m, ret := device.GetMemoryInfo(); ret == nvml.SUCCESS {
		g(c.memTotal, float64(m.Total))
		g(c.memUsed, float64(m.Used))
		g(c.memFree, float64(m.Free))
	}
	if b, ret := device.GetBAR1MemoryInfo(); ret == nvml.SUCCESS {
		g(c.bar1MemTotal, float64(b.Bar1Total))
		g(c.bar1MemUsed, float64(b.Bar1Used))
	}

	// --- Temperature ---
	if temp, ret := device.GetTemperature(nvml.TEMPERATURE_GPU); ret == nvml.SUCCESS {
		g(c.gpuTemp, float64(temp))
	}

	// --- Power (NVML reports in mW; convert to W) ---
	if pw, ret := device.GetPowerUsage(); ret == nvml.SUCCESS {
		g(c.powerUsage, float64(pw)/1000.0)
	}
	if pl, ret := device.GetPowerManagementLimit(); ret == nvml.SUCCESS {
		g(c.powerLimit, float64(pl)/1000.0)
	}

	// --- Clocks ---
	if clk, ret := device.GetClockInfo(nvml.CLOCK_SM); ret == nvml.SUCCESS {
		g(c.clockSM, float64(clk))
	}
	if clk, ret := device.GetClockInfo(nvml.CLOCK_MEM); ret == nvml.SUCCESS {
		g(c.clockMem, float64(clk))
	}
	if clk, ret := device.GetClockInfo(nvml.CLOCK_GRAPHICS); ret == nvml.SUCCESS {
		g(c.clockGraphics, float64(clk))
	}

	// --- PCIe throughput (KB/s, sampled rate — use Gauge) ---
	if tx, ret := device.GetPcieThroughput(nvml.PCIE_UTIL_TX_BYTES); ret == nvml.SUCCESS {
		g(c.pcieTxThroughput, float64(tx))
	}
	if rx, ret := device.GetPcieThroughput(nvml.PCIE_UTIL_RX_BYTES); ret == nvml.SUCCESS {
		g(c.pcieRxThroughput, float64(rx))
	}

	// --- NVLink 4.0 ---
	c.collectNVLink(ch, device, labels)

	// --- ECC errors ---
	if v, ret := device.GetTotalEccErrors(nvml.MEMORY_ERROR_TYPE_CORRECTED, nvml.VOLATILE_ECC); ret == nvml.SUCCESS {
		ctr(c.eccVolCorr, float64(v))
	}
	if v, ret := device.GetTotalEccErrors(nvml.MEMORY_ERROR_TYPE_UNCORRECTED, nvml.VOLATILE_ECC); ret == nvml.SUCCESS {
		ctr(c.eccVolUncorr, float64(v))
	}
	if v, ret := device.GetTotalEccErrors(nvml.MEMORY_ERROR_TYPE_CORRECTED, nvml.AGGREGATE_ECC); ret == nvml.SUCCESS {
		ctr(c.eccAggCorr, float64(v))
	}
	if v, ret := device.GetTotalEccErrors(nvml.MEMORY_ERROR_TYPE_UNCORRECTED, nvml.AGGREGATE_ECC); ret == nvml.SUCCESS {
		ctr(c.eccAggUncorr, float64(v))
	}

	// --- Clock throttle reasons ---
	if reasons, ret := device.GetCurrentClocksThrottleReasons(); ret == nvml.SUCCESS {
		for mask, reasonName := range throttleReasonMap {
			active := 0.0
			if reasons&mask != 0 {
				active = 1.0
			}
			g(c.throttleReason, active, reasonName)
		}
	}

	// --- Running processes ---
	if procs, ret := device.GetComputeRunningProcesses(); ret == nvml.SUCCESS {
		g(c.computeProcs, float64(len(procs)))
	}
	if procs, ret := device.GetGraphicsRunningProcesses(); ret == nvml.SUCCESS {
		g(c.graphicsProcs, float64(len(procs)))
	}
}

func (c *GPUCollector) collectNVLink(ch chan<- prometheus.Metric, device nvml.Device, labels []string) {
	for link := 0; link < nvlinkMaxLinks; link++ {
		state, ret := device.GetNvLinkState(link)
		linkStr := strconv.Itoa(link)

		// Always emit state metric (0 for inactive/error, 1 for active)
		active := 0.0
		if ret == nvml.SUCCESS && state == nvml.FEATURE_ENABLED {
			active = 1.0
		}
		nvlLabelVals := append(append(make([]string, 0, len(labels)+1), labels...), linkStr)
		ch <- prometheus.MustNewConstMetric(c.nvlinkState, prometheus.GaugeValue, active, nvlLabelVals...)

		if active != 1.0 {
			continue
		}

		// Utilization counter 0: raw byte counters, cumulative since reset.
		rx, tx, ret := device.GetNvLinkUtilizationCounter(link, 0)
		if ret == nvml.SUCCESS {
			ch <- prometheus.MustNewConstMetric(c.nvlinkRxBytes, prometheus.CounterValue, float64(rx), nvlLabelVals...)
			ch <- prometheus.MustNewConstMetric(c.nvlinkTxBytes, prometheus.CounterValue, float64(tx), nvlLabelVals...)
		}
	}
}

// throttleReasonMap maps NVML bitmask values to human-readable label values.
var throttleReasonMap = map[uint64]string{
	nvml.ClocksThrottleReasonGpuIdle:                   "gpu_idle",
	nvml.ClocksThrottleReasonApplicationsClocksSetting: "applications_clocks",
	nvml.ClocksThrottleReasonSwPowerCap:                "sw_power_cap",
	nvml.ClocksThrottleReasonHwSlowdown:                "hw_slowdown",
	nvml.ClocksThrottleReasonSyncBoost:                 "sync_boost",
	nvml.ClocksThrottleReasonSwThermalSlowdown:         "sw_thermal_slowdown",
	nvml.ClocksThrottleReasonHwThermalSlowdown:         "hw_thermal_slowdown",
	nvml.ClocksThrottleReasonHwPowerBrakeSlowdown:      "hw_power_brake_slowdown",
	nvml.ClocksThrottleReasonDisplayClockSetting:       "display_clock_setting",
}

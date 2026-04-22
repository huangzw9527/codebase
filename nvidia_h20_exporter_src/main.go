package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/NVIDIA/go-nvml/pkg/nvml"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	listenAddr := flag.String("web.listen-address", ":62742", "Address to listen on for telemetry")
	metricsPath := flag.String("web.telemetry-path", "/metrics", "Path under which to expose metrics")
	flag.Parse()

	ret := nvml.Init()
	if ret != nvml.SUCCESS {
		log.Fatalf("Failed to initialize NVML: %v", nvml.ErrorString(ret))
	}
	defer nvml.Shutdown()

	collector := NewGPUCollector()
	prometheus.MustRegister(collector)

	http.Handle(*metricsPath, promhttp.Handler())
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>NVIDIA H20 Exporter</title></head>` +
			`<body><h1>NVIDIA H20 GPU Exporter</h1>` +
			`<p><a href="` + *metricsPath + `">Metrics</a></p></body></html>`))
	})

	log.Printf("Starting NVIDIA H20 exporter, listen=%s path=%s", *listenAddr, *metricsPath)
	if err := http.ListenAndServe(*listenAddr, nil); err != nil {
		log.Fatalf("HTTP server error: %v", err)
	}
}

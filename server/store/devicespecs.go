package store

import "context"

// ClientSpecs, makinenin donanim ozeti (protocol.DeviceSpecs'in saklanan, temizlenmis hali). Okunamayan alan
// bos/0 kalir. Yalniz istemci kaydiyla birlikte, ayni gorunurluk kurallariyla doner.
type ClientSpecs struct {
	OSName        string   `json:"os_name,omitempty"`
	OSVersion     string   `json:"os_version,omitempty"`
	Arch          string   `json:"arch,omitempty"`
	CPUModel      string   `json:"cpu_model,omitempty"`
	CPUThreads    int      `json:"cpu_threads,omitempty"`
	CPUCores      int      `json:"cpu_cores,omitempty"`
	MemoryTotalMB uint64   `json:"memory_total_mb,omitempty"`
	DiskTotalGB   uint64   `json:"disk_total_gb,omitempty"`
	GPUs          []string `json:"gpus,omitempty"`
	Virtual       string   `json:"virtual,omitempty"`
}

// DeviceSpecsStore, donanim ozetini yazar (pgstore saglar). specs nil: kayit silinir (specs ve specs_at NULL).
type DeviceSpecsStore interface {
	SetClientSpecs(ctx context.Context, tenantID, clientID string, specs *ClientSpecs) error
}

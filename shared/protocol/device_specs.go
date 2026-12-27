package protocol

// Cihaz ozellikleri: makinenin sahibine panelde gosterilen donanim ozeti.
//
// Seri numarasi, MAC adresi, kullanici adi, dosya yolu, kurulu ya da calisan program listesi ASLA
// gonderilmez. Istemci FeatureDeviceSpecs ilan eder; sunucu ayni ozelligi onaylarsa istemci el
// sikismadan sonra bir kez device_specs gonderir. Kullanici paylasimi kapattiysa Off=true gonderilir ve
// sunucu daha once sakladigi ozeti siler. Eski taraflar bu mesaji hic gondermez / yok sayar.

// FeatureDeviceSpecs, device_specs mesajinin desteklendigini bildirir.
const FeatureDeviceSpecs = "device_specs_v1"

// TypeDeviceSpecs, istemci -> sunucu donanim ozeti.
const TypeDeviceSpecs MessageType = "device_specs"

// DeviceSpecs alanlari istege baglidir: okunamayan bos/0 kalir, tahmin edilmez.
type DeviceSpecs struct {
	Type MessageType `json:"type"`
	// Off: kullanici paylasimi kapatti; diger alanlar bostur, sunucu kaydi siler.
	Off           bool     `json:"off,omitempty"`
	OSName        string   `json:"os_name,omitempty"`    // "Windows 11 Pro", "Ubuntu 24.04", "macOS"
	OSVersion     string   `json:"os_version,omitempty"` // "10.0.22631", "24.04", "14.5"
	Arch          string   `json:"arch,omitempty"`       // "amd64"
	CPUModel      string   `json:"cpu_model,omitempty"`
	CPUThreads    int      `json:"cpu_threads,omitempty"` // mantiksal
	CPUCores      int      `json:"cpu_cores,omitempty"`   // fiziksel; bilinmiyorsa 0
	MemoryTotalMB uint64   `json:"memory_total_mb,omitempty"`
	DiskTotalGB   uint64   `json:"disk_total_gb,omitempty"` // sistem diski
	GPUs          []string `json:"gpus,omitempty"`          // model adlari, en cok 4
	Virtual       string   `json:"virtual,omitempty"`       // "vm" | "container" | ""
}

package specs

// Linux toplama mantigi. Dosya sistemi erisimi soyutlanir (testler sahte verir); bu yuzden derleme
// etiketi yoktur.

import (
	"bufio"
	"strings"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

type linuxEnv struct {
	readFile func(string) ([]byte, error)
	readDir  func(string) ([]string, error)
	exists   func(string) bool
}

func (e linuxEnv) str(p string) string {
	b, err := e.readFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func collectLinux(e linuxEnv, d *protocol.DeviceSpecs) {
	d.OSName, d.OSVersion = parseOSRelease(e.str("/etc/os-release"))
	if d.OSName == "" {
		d.OSName = "Linux"
	}
	model, threads, cores := parseCPUInfo(e.str("/proc/cpuinfo"))
	d.CPUModel, d.CPUCores = model, cores
	if threads > 0 {
		d.CPUThreads = threads
	}
	d.GPUs = linuxGPUs(e)
	d.Virtual = linuxVirtual(e)
}

// parseOSRelease: "Ubuntu" + "24.04" -> ("Ubuntu 24.04", "24.04").
func parseOSRelease(s string) (name, version string) {
	m := map[string]string{}
	for _, ln := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(ln), "="); ok {
			m[k] = strings.Trim(v, `"'`)
		}
	}
	name, version = m["NAME"], m["VERSION_ID"]
	if name != "" && version != "" {
		name += " " + version
	}
	return name, version
}

// parseCPUInfo: model adi, mantiksal islemci sayisi, fiziksel cekirdek sayisi (bilinmiyorsa 0).
func parseCPUInfo(s string) (model string, threads, cores int) {
	seen := map[string]bool{}
	phys := "0"
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			threads++
		case "model name":
			if model == "" {
				model = v
			}
		case "physical id":
			phys = v
		case "core id":
			seen[phys+"/"+v] = true
		}
	}
	return model, threads, len(seen)
}

var pciVendors = map[string]string{
	"10de": "NVIDIA", "1002": "AMD", "8086": "Intel", "1af4": "Virtio", "15ad": "VMware", "1234": "QEMU",
	"1414": "Microsoft", "80ee": "VirtualBox", "1a03": "ASPEED", "102b": "Matrox", "106b": "Apple",
}

func linuxGPUs(e linuxEnv) []string {
	devs, err := e.readDir("/sys/bus/pci/devices")
	if err != nil {
		return nil
	}
	var ids string
	for _, p := range []string{"/usr/share/misc/pci.ids", "/usr/share/hwdata/pci.ids", "/usr/share/pci.ids"} {
		if ids = e.str(p); ids != "" {
			break
		}
	}
	var out []string
	for _, dev := range devs {
		base := "/sys/bus/pci/devices/" + dev
		if !strings.HasPrefix(e.str(base+"/class"), "0x03") {
			continue
		}
		vid := strings.TrimPrefix(e.str(base+"/vendor"), "0x")
		did := strings.TrimPrefix(e.str(base+"/device"), "0x")
		name := pciDeviceName(ids, vid, did)
		vendor := pciVendors[vid]
		switch {
		case name != "" && vendor != "":
			name = vendor + " " + name
		case name == "":
			name = vendor
		}
		if name != "" {
			out = append(out, name)
		}
		if len(out) == maxGPUs {
			break
		}
	}
	return out
}

// pciDeviceName, pci.ids icinden aygit adi; "GA106 [GeForce RTX 3060]" -> "GeForce RTX 3060".
func pciDeviceName(ids, vendor, device string) string {
	if ids == "" || vendor == "" || device == "" {
		return ""
	}
	in := false
	for _, ln := range strings.Split(ids, "\n") {
		if ln == "" || ln[0] == '#' {
			continue
		}
		if ln[0] != '\t' {
			if in {
				break
			}
			in = strings.HasPrefix(ln, vendor+" ")
			continue
		}
		if !in || strings.HasPrefix(ln, "\t\t") {
			continue
		}
		if rest, ok := strings.CutPrefix(ln[1:], device+" "); ok {
			rest = strings.TrimSpace(rest)
			if i, j := strings.LastIndex(rest, "["), strings.LastIndex(rest, "]"); i >= 0 && j > i+1 {
				rest = rest[i+1 : j]
			}
			return rest
		}
	}
	return ""
}

func linuxVirtual(e linuxEnv) string {
	if e.exists("/.dockerenv") || e.exists("/run/.containerenv") {
		return "container"
	}
	cg := e.str("/proc/1/cgroup")
	for _, k := range []string{"docker", "kubepods", "/lxc", "containerd", "libpod"} {
		if strings.Contains(cg, k) {
			return "container"
		}
	}
	if virtualFromDMI(e.str("/sys/class/dmi/id/sys_vendor"), e.str("/sys/class/dmi/id/product_name")) ||
		strings.Contains(strings.ToLower(e.str("/proc/sys/kernel/osrelease")), "microsoft") { // WSL
		return "vm"
	}
	return ""
}

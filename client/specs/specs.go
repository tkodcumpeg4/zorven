// Package specs, panelde makinenin sahibine gosterilen donanim ozetini toplar
// (protocol.DeviceSpecs). Seri numarasi, MAC, kullanici adi, dosya yolu ya da program listesi OKUNMAZ.
// Okunamayan alan bos kalir; toplama en cok Timeout surer.
package specs

import (
	"context"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/tkodcumpeg4/zorven/client/metrics"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Timeout, toplamanin ust siniri.
const Timeout = 5 * time.Second

const (
	maxText = 128
	maxGPUs = 4
)

// Collect, bu makinenin ozetini doner.
func Collect(ctx context.Context) protocol.DeviceSpecs {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	d := protocol.DeviceSpecs{
		Type:          protocol.TypeDeviceSpecs,
		Arch:          runtime.GOARCH,
		CPUThreads:    runtime.NumCPU(),
		MemoryTotalMB: metrics.MemoryTotalMB(),
	}
	collectOS(ctx, &d)
	return sanitize(d)
}

// Off, paylasim kapaliyken gonderilen mesaj (baska hicbir alan yok).
func Off() protocol.DeviceSpecs {
	return protocol.DeviceSpecs{Type: protocol.TypeDeviceSpecs, Off: true}
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	return s
}

func sanitize(d protocol.DeviceSpecs) protocol.DeviceSpecs {
	d.OSName, d.OSVersion, d.CPUModel = clean(d.OSName), clean(d.OSVersion), clean(d.CPUModel)
	var gpus []string
	for _, g := range d.GPUs {
		if g = clean(g); g != "" && len(gpus) < maxGPUs {
			gpus = append(gpus, g)
		}
	}
	d.GPUs = gpus
	return d
}

// virtualFromDMI, BIOS uretici/urun adindan sanal makine tespiti.
func virtualFromDMI(vendor, product string) bool {
	v, p := strings.ToLower(vendor), strings.ToLower(product)
	all := v + " " + p
	for _, k := range []string{"qemu", "kvm", "vmware", "virtualbox", "innotek", "xen", "bochs", "parallels", "google compute engine", "openstack", "digitalocean", "vserver", "bhyve"} {
		if strings.Contains(all, k) {
			return true
		}
	}
	// Surface de "Microsoft Corporation"dir: yalniz urun "Virtual Machine" ise sanal.
	if strings.Contains(p, "virtual machine") {
		return true
	}
	return strings.Contains(v, "amazon ec2") && !strings.Contains(p, "metal")
}

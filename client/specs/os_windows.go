package specs

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

const displayClass = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`

func regString(path, name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return s
}

func regUint(path, name string) uint64 {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return 0
	}
	return v
}

func collectOS(_ context.Context, d *protocol.DeviceSpecs) {
	const nt = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	name := regString(nt, "ProductName")
	build := regString(nt, "CurrentBuild")
	// Windows 11 de ProductName'de "Windows 10" yazar.
	if n, err := strconv.Atoi(build); err == nil && n >= 22000 {
		name = strings.Replace(name, "Windows 10", "Windows 11", 1)
	}
	if name == "" {
		name = "Windows"
	}
	d.OSName = name
	if maj := regUint(nt, "CurrentMajorVersionNumber"); maj > 0 && build != "" {
		d.OSVersion = fmt.Sprintf("%d.%d.%s", maj, regUint(nt, "CurrentMinorVersionNumber"), build)
	}
	d.CPUModel = regString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString")
	d.CPUCores = physicalCores()

	const bios = `HARDWARE\DESCRIPTION\System\BIOS`
	if virtualFromDMI(regString(bios, "SystemManufacturer"), regString(bios, "SystemProductName")) {
		d.Virtual = "vm"
	}

	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	if p, err := windows.UTF16PtrFromString(drive + `\`); err == nil {
		var free, total, totalFree uint64
		if windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree) == nil {
			d.DiskTotalGB = total >> 30
		}
	}
	d.GPUs = windowsGPUs()
}

func windowsGPUs() []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, displayClass, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	subs, err := k.ReadSubKeyNames(64)
	if err != nil && len(subs) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range subs {
		if _, err := strconv.Atoi(s); err != nil {
			continue // "Properties" gibi alt anahtarlar
		}
		if n := regString(displayClass+`\`+s, "DriverDesc"); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

var procLogicalProcessorInfoEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLogicalProcessorInformationEx")

// physicalCores, RelationProcessorCore (0) kayitlarini sayar; alinamazsa 0.
func physicalCores() int {
	if procLogicalProcessorInfoEx.Find() != nil {
		return 0
	}
	var size uint32
	procLogicalProcessorInfoEx.Call(0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 1<<20 {
		return 0
	}
	buf := make([]byte, size)
	r, _, _ := procLogicalProcessorInfoEx.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return 0
	}
	n := 0
	for off := 0; off+8 <= int(size); {
		l := int(binary.LittleEndian.Uint32(buf[off+4:]))
		if l <= 0 {
			break
		}
		n++
		off += l
	}
	return n
}

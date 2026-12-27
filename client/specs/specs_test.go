package specs

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

func TestCollectLinuxFake(t *testing.T) {
	files := map[string]string{
		"/etc/os-release":              "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nPRETTY_NAME=\"x\"\n",
		"/proc/cpuinfo":                "processor : 0\nmodel name : Test CPU\nphysical id : 0\ncore id : 0\n\nprocessor : 1\nmodel name : Test CPU\nphysical id : 0\ncore id : 0\n",
		"/sys/bus/pci/devices/a/class": "0x030000\n", "/sys/bus/pci/devices/a/vendor": "0x10de\n", "/sys/bus/pci/devices/a/device": "0x2504\n",
		"/sys/bus/pci/devices/b/class": "0x030200\n", "/sys/bus/pci/devices/b/vendor": "0x8086\n", "/sys/bus/pci/devices/b/device": "0xffff\n",
		"/sys/bus/pci/devices/c/class": "0x020000\n",
		"/usr/share/misc/pci.ids":      "10de  NVIDIA Corporation\n\t2504  GA106 [GeForce RTX 3060]\n\t\t1043 1 x\n8086  Intel\n",
		"/sys/class/dmi/id/sys_vendor": "QEMU\n",
	}
	e := linuxEnv{
		readFile: func(p string) ([]byte, error) {
			if v, ok := files[p]; ok {
				return []byte(v), nil
			}
			return nil, os.ErrNotExist
		},
		readDir: func(string) ([]string, error) { return []string{"a", "b", "c"}, nil },
		exists:  func(string) bool { return false },
	}
	var d protocol.DeviceSpecs
	collectLinux(e, &d)
	if d.OSName != "Ubuntu 24.04" || d.CPUModel != "Test CPU" || d.CPUThreads != 2 || d.CPUCores != 1 || d.Virtual != "vm" ||
		strings.Join(d.GPUs, ",") != "NVIDIA GeForce RTX 3060,Intel" {
		t.Fatalf("%+v", d)
	}
}

func TestCollectReal(t *testing.T) {
	d := Collect(context.Background())
	if d.Type != protocol.TypeDeviceSpecs || d.CPUThreads < 1 || d.Off {
		t.Fatalf("%+v", d)
	}
	if o := Off(); !o.Off || o.OSName != "" {
		t.Fatalf("%+v", o)
	}
}

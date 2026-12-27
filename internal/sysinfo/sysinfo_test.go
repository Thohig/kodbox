package sysinfo

import "testing"

func TestParse(t *testing.T) {
	os := parseOSRelease("NAME=\"Debian GNU/Linux\"\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\n")
	if os != "Debian GNU/Linux 13 (trixie)" {
		t.Fatalf("os-release: %q", os)
	}
	mem := parseMeminfo("MemTotal:        3915776 kB\nMemFree:          123456 kB\nMemAvailable:    3000000 kB\n")
	if mem["MemTotal"] != 3915776*1024 || mem["MemAvailable"] != 3000000*1024 {
		t.Fatalf("meminfo: %v", mem)
	}
}

func TestSize(t *testing.T) {
	for bytes, want := range map[uint64]string{0: "0 B", 900: "900 B", 1536: "1,5 kB", 4 << 30: "4,0 GB", 37 << 30: "37,0 GB", 200 << 20: "200 MB"} {
		if got := Size(bytes); got != want {
			t.Errorf("Size(%d) = %q, väntade %q", bytes, got, want)
		}
	}
}

func TestReadWorksHere(t *testing.T) {
	info := NewReader(t.TempDir()).Get()
	if info.OS == "" || info.CPUs < 1 || info.DiskTotal == 0 || info.DiskFree > info.DiskTotal {
		t.Fatalf("uppgifterna: %+v", info)
	}
}

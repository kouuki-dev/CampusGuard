package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	elfAMD64 = 0x3e
	elfARM64 = 0xb7
)

func writeELF(t *testing.T, path string, machine byte) {
	t.Helper()
	b := make([]byte, 64)
	copy(b, "\x7fELF\x02\x01\x01")
	b[16] = 2
	b[18] = machine
	writeTestFile(t, path, b)
}

func writeTestFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

// runInstall sources deploy/install.sh from dir and runs main with every
// system-changing command replaced by a stub that prints "CALL <command>".
func runInstall(t *testing.T, dir, unameM string, args ...string) (string, error) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	const harness = `
source "$1/install.sh"
machine="$2"
shift 2
uname() { echo "$machine"; }
need_root() { :; }
systemd_running() { return 0; }
id() { return 1; }
for c in useradd install chown chmod systemctl rm; do
  eval "$c() { echo \"CALL $c \$*\"; }"
done
main "$@"
`
	out, err := exec.Command(bash, append([]string{"-c", harness, "harness", dir, unameM}, args...)...).CombinedOutput()
	return string(out), err
}

func copyInstallFiles(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"install.sh", "campusguard.service", "config.example.json"} {
		b, err := os.ReadFile(filepath.Join("..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name), b)
	}
}

func TestInstallScriptSelectsHostBinaryFromSourceTree(t *testing.T) {
	root := t.TempDir()
	deploy := filepath.Join(root, "deploy")
	copyInstallFiles(t, deploy)
	writeELF(t, filepath.Join(root, "release", "campusguard-linux-arm64"), elfARM64)
	writeELF(t, filepath.Join(root, "release", "campusguard-linux-amd64"), elfAMD64)

	for machine, want := range map[string]string{
		"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64",
	} {
		t.Run(machine, func(t *testing.T) {
			out, err := runInstall(t, deploy, machine)
			if err != nil {
				t.Fatalf("install failed: %v\n%s", err, out)
			}
			if !strings.Contains(out, "release/campusguard-linux-"+want+" /usr/local/bin/campusguard\n") {
				t.Errorf("did not install the %s binary:\n%s", want, out)
			}
			if !strings.Contains(out, "CALL systemctl restart campusguard\n") {
				t.Errorf("service not restarted:\n%s", out)
			}
		})
	}
}

func TestInstallScriptOnlyOtherArchBuilt(t *testing.T) {
	root := t.TempDir()
	deploy := filepath.Join(root, "deploy")
	copyInstallFiles(t, deploy)
	writeELF(t, filepath.Join(root, "release", "campusguard-linux-arm64"), elfARM64)

	out, err := runInstall(t, deploy, "x86_64")
	if err == nil || strings.Contains(out, "CALL ") {
		t.Fatalf("expected refusal without changes, err=%v\n%s", err, out)
	}
}

func TestInstallScriptPackageArchCheck(t *testing.T) {
	cases := []struct {
		name    string
		machine string
		elf     byte // 0 writes a non-ELF file
		args    []string
		ok      bool
	}{
		{"amd64_match", "x86_64", elfAMD64, nil, true},
		{"arm64_match", "aarch64", elfARM64, nil, true},
		{"arm64_package_on_amd64", "x86_64", elfARM64, nil, false},
		{"amd64_package_on_arm64", "aarch64", elfAMD64, nil, false},
		{"force_does_not_bypass_mismatch", "x86_64", elfARM64, []string{"--force"}, false},
		{"not_elf", "x86_64", 0, nil, false},
		{"other_host", "riscv64", elfAMD64, nil, false},
		{"other_host_force", "riscv64", elfAMD64, []string{"--force"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			copyInstallFiles(t, dir)
			bin := filepath.Join(dir, "campusguard")
			if c.elf == 0 {
				writeTestFile(t, bin, []byte("#!/bin/sh\necho not an ELF binary\n"))
			} else {
				writeELF(t, bin, c.elf)
			}
			out, err := runInstall(t, dir, c.machine, c.args...)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok = %v\n%s", err, c.ok, out)
			}
			if changed := strings.Contains(out, "CALL "); changed != c.ok {
				t.Errorf("system changed = %v, want %v\n%s", changed, c.ok, out)
			}
		})
	}
}

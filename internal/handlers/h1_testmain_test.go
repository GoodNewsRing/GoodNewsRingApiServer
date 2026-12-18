package handlers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestH1InitializeSuccessChildProcess 以子进程方式运行 TestH1InitializeSuccess，
// 验证 Initialize 完整成功路径（写 .env + 返回 auto_restart + 1.2s 后 os.Exit(0)）。
func TestH1InitializeSuccessChildProcess(t *testing.T) {
	if os.Getenv("H1_INIT_CHILD") == "1" {
		t.Skip("child process")
	}
	if _, err := os.Stat("/tmp/h1mysql/mysql.sock"); err != nil {
		t.Skip("no local MySQL socket")
	}

	dir := t.TempDir()
	// -test.paniconexit0=false 让子进程容忍 handler 内部的 os.Exit(0)，
	// 避免它把「自动重启」当成异常而 panic。
	cmd := exec.Command(os.Args[0],
		"-test.run=^TestH1InitializeSuccess$",
		"-test.count=1",
		"-test.v",
		"-test.paniconexit0=false",
	)
	cmd.Env = append(os.Environ(), "H1_INIT_CHILD=1")
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	out := string(output)

	if err != nil {
		// 预期子进程在 handler 的 os.Exit(0) 后以 0 退出；非 0 视为失败。
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "=== RUN   TestH1InitializeSuccess") {
		t.Fatalf("child did not run expected test:\n%s", out)
	}

	envData, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatalf("read child .env: %v\n%s", err, out)
	}
	if !strings.Contains(string(envData), "SETUP_COMPLETED=true") {
		t.Fatalf("unexpected env:\n%s", envData)
	}

	childLogPath := filepath.Join(dir, "child.log")
	if err := os.WriteFile(childLogPath, output, 0o600); err != nil {
		t.Fatalf("write child log: %v", err)
	}
}

package launchd

import (
	"os"
	"strings"
	"testing"
)

func TestWritePlistUsesSuccessfulExitKeepAlive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := WritePlist("/tmp/tabghostty-daemon"); err != nil {
		t.Fatal(err)
	}
	path, err := PlistPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "com.tabghostty.daemon.plist") {
		t.Fatalf("plist path = %q, want com.tabghostty.daemon.plist suffix", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "<string>com.tabghostty.daemon</string>") {
		t.Fatalf("plist missing Tabghostty label: %s", content)
	}
	if !strings.Contains(content, "<key>SuccessfulExit</key>") {
		t.Fatalf("plist missing SuccessfulExit KeepAlive key: %s", content)
	}
	if strings.Contains(content, "<key>KeepAlive</key>\n  <true/>") {
		t.Fatalf("plist still uses unconditional KeepAlive: %s", content)
	}
}

func TestWritePlistUsesDedicatedStdioLog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := WritePlist("/tmp/tabghostty-daemon"); err != nil {
		t.Fatal(err)
	}
	path, err := PlistPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "Library/Logs/Tabghostty/daemon.stdio.log") {
		t.Fatalf("plist missing Tabghostty stdio log path: %s", content)
	}
	if got := strings.Count(content, "daemon.stdio.log"); got != 2 {
		t.Fatalf("stdio log path count = %d, want 2", got)
	}
}

func TestWritePlistEscapesXMLValues(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := WritePlist("/tmp/tabghostty-daemon&<binary>"); err != nil {
		t.Fatal(err)
	}
	path, err := PlistPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "/tmp/tabghostty-daemon&amp;&lt;binary&gt;") {
		t.Fatalf("plist contains unescaped binary path: %s", data)
	}
}

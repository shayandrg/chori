package torclient

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestRuntime(t *testing.T) {
	path := os.Getenv("CHORI_TEST_TOR")
	if path == "" {
		t.Skip("set CHORI_TEST_TOR for live bootstrap")
	}
	path, _ = filepath.Abs(path)
	c, err := launch(context.Background(), path, t.TempDir(), Direct)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !Owns(uint32(c.cmd.Process.Pid)) {
		t.Fatal("missing capture exclusion")
	}
}

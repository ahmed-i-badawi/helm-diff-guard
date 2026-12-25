package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	beforeFile := filepath.Join(dir, "before.yaml")
	afterFile := filepath.Join(dir, "after.yaml")

	before := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: ledger-wal
  namespace: payments
`
	after := `
apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
  namespace: payments
`
	if err := os.WriteFile(beforeFile, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(afterFile, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"--before", beforeFile, "--after", afterFile, "--format", "text"}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit code 1, got %d (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "DeletedPVC") {
		t.Fatalf("expected DeletedPVC in output, got %s", out.String())
	}

	out.Reset()
	code = run([]string{"--fail-on-issues=false", beforeFile, afterFile}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit code 0 when --fail-on-issues=false, got %d", code)
	}

	out.Reset()
	code = run([]string{"--before", beforeFile, "--after", afterFile, "--ignore-kind", "ConfigMap,PersistentVolumeClaim"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit code 0 when PersistentVolumeClaim is ignored, got %d (output: %s)", code, out.String())
	}
}

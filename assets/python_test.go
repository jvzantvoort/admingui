package assets_test

import (
	"os/exec"
	"testing"
)

// TestPythonModule runs the unit tests of the Python example's admingui_logging module,
// which deliver SIGTERM at exact moments (while a stage starts, in the middle of a log
// line) that the end-to-end test can only hit by chance.
func TestPythonModule(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	cmd := exec.Command("python3", "-B", "testdata/admingui_logging_test.py",
		"examples/hello/tasks/python-command")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

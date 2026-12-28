package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
)

// TestStartNeedsAnAppKey runs Start in a process of its own, since it ends the
// process.
func TestStartNeedsAnAppKey(t *testing.T) {
	if os.Getenv("GOING_TEST_START") == "1" {
		App{}.Start()
		return
	}

	command := exec.Command(os.Args[0], "-test.run=^TestStartNeedsAnAppKey$")
	command.Env = append(os.Environ(), "GOING_TEST_START=1", constants.APP_Key+"=")
	command.WaitDelay = time.Second
	timeout := time.AfterFunc(10*time.Second, func() { command.Process.Kill() })
	defer timeout.Stop()

	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatal("Start ran without an APP_KEY")
	}
	if !strings.Contains(string(output), "APP_KEY is not set") {
		t.Fatalf("Start failed with another message:\n%s", output)
	}
}

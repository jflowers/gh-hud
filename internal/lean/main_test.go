package lean

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMain runs the tests, or, started under the name claude (see
// nativeClaude), sleeps for its argument's seconds: a native stand-in
// for claude that a SIGTERM ends with the signal's default action.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "claude" {
		if len(os.Args) < 2 {
			fmt.Fprintln(os.Stderr, "claude: want a number of seconds")
			os.Exit(2)
		}
		d, err := time.ParseDuration(os.Args[1] + "s")
		if err != nil {
			fmt.Fprintln(os.Stderr, "claude:", err)
			os.Exit(2)
		}
		time.Sleep(d)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

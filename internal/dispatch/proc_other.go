//go:build !linux && !darwin

package dispatch

// The hub targets Linux and macOS; this file exists for GOOS
// completeness. On every other platform it installs a constant
// procStartToken that never reads host state and always reports
// errProcUnsupported, so verifyPID reports the platform as
// unsupported instead of guessing at process identity. It also clears
// procIdentitySupported, so the lean reaper knows — without reading a
// single pid — that this build can never verify one and routes a
// previous incarnation's runs through FR-004's bounded window
// (lean.go). The real readers live in proc_linux.go and
// proc_darwin.go, which arrive with the rest of this change and
// replace this stub on the platforms the hub actually runs on.
func init() {
	procIdentitySupported = false
	procStartToken = func(_ int) (uint64, error) {
		return 0, errProcUnsupported
	}
}

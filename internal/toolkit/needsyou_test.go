package toolkit

import "testing"

// NeedsYou says why a target waits on a person, "" when it doesn't.
func TestTargetRunNeedsYou(t *testing.T) {
	cases := []struct {
		name string
		run  TargetRun
		want string
	}{
		{"failed", TargetRun{Status: StatusFailed}, "failed"},
		{"refused", TargetRun{Status: StatusRefused}, "refused"},
		{"merged though held", TargetRun{PRState: PRMerged, Held: true}, ""},
		{"closed with CI failing", TargetRun{PRState: PRClosed, CI: "fail"}, ""},
		{"held", TargetRun{PRState: "OPEN", Held: true}, "held"},
		{"CI failing", TargetRun{PRState: "OPEN", CI: "fail"}, "CI failing"},
		{"on its way", TargetRun{PRState: "OPEN", CI: "pending"}, ""},
	}
	for _, c := range cases {
		got := c.run.NeedsYou()
		if got != c.want {
			t.Errorf("%s: NeedsYou = %q, want %q", c.name, got, c.want)
		}
	}
}

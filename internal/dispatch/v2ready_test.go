package dispatch

import (
	"net/http"
	"testing"
)

// getPastStartup calls get until it answers anything but 503 Service
// Unavailable, the status a starting opencode v2 server gives while its
// port already accepts connections. Before each retry it asks more,
// which waits and reports whether the caller's bound allows another
// try. It returns the last status and body, so a server that never
// becomes ready comes back as its 503 with the reason in the body.
func getPastStartup(get func() (int, string), more func() bool) (int, string) {
	for {
		code, body := get()
		if code != http.StatusServiceUnavailable || !more() {
			return code, body
		}
	}
}

func TestGetPastStartup(t *testing.T) {
	type reply struct {
		code int
		body string
	}
	cases := []struct {
		name      string
		replies   []reply
		tries     int // how many retries more allows
		wantCode  int
		wantBody  string
		wantCalls int
	}{
		{"ready at once", []reply{{200, "ok"}}, 5, 200, "ok", 1},
		{"503 while starting, then ready", []reply{{503, "starting"}, {503, "starting"}, {200, "ok"}}, 5, 200, "ok", 3},
		{"never ready fails with the 503", []reply{{503, "a"}, {503, "b"}, {503, "c"}}, 2, 503, "c", 3},
		{"401 is not retried", []reply{{401, "nope"}, {200, "ok"}}, 5, 401, "nope", 1},
		{"500 is not retried", []reply{{500, "boom"}, {200, "ok"}}, 5, 500, "boom", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, retries := 0, 0
			get := func() (int, string) {
				r := tc.replies[calls]
				calls++
				return r.code, r.body
			}
			more := func() bool {
				if retries >= tc.tries {
					return false
				}
				retries++
				return true
			}
			code, body := getPastStartup(get, more)
			if code != tc.wantCode || body != tc.wantBody {
				t.Errorf("got %d %q, want %d %q", code, body, tc.wantCode, tc.wantBody)
			}
			if calls != tc.wantCalls {
				t.Errorf("get called %d times, want %d", calls, tc.wantCalls)
			}
		})
	}
}
